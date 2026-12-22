package adm

import (
	"bytes"
	"context"
	"errors"
	"io"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KubeOperator/KubeOperator/pkg/constant"
	"github.com/KubeOperator/KubeOperator/pkg/model"
	clusterUtil "github.com/KubeOperator/KubeOperator/pkg/util/cluster"
	"github.com/KubeOperator/KubeOperator/pkg/util/kobe"
	"github.com/KubeOperator/kobe/api"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

type recordedCall struct {
	Playbook  string
	Tag       string
	Targets   []string
	ExtraVars map[string]string
}

type recordingKobe struct {
	targets   []string
	extraVars map[string]string
	onRun     func(call recordedCall) error
}

func (r *recordingKobe) RunPlaybook(name, tag string) (string, error) {
	cpVars := make(map[string]string, len(r.extraVars))
	for k, v := range r.extraVars {
		cpVars[k] = v
	}
	call := recordedCall{
		Playbook:  name,
		Tag:       tag,
		Targets:   append([]string(nil), r.targets...),
		ExtraVars: cpVars,
	}
	if r.onRun != nil {
		if err := r.onRun(call); err != nil {
			return "task-fail", err
		}
	}
	return "task-ok", nil
}

func (r *recordingKobe) Watch(writer io.Writer, taskId string) error { return nil }
func (r *recordingKobe) GetResult(taskId string) (*api.Result, error) {
	return &api.Result{Finished: true, Success: true, Content: `{"plays":[]}`}, nil
}
func (r *recordingKobe) SetVar(key, value string) {
	if r.extraVars == nil {
		r.extraVars = map[string]string{}
	}
	r.extraVars[key] = value
}

// installFakeClusterReactors adds node-scoped pod filtering and eviction deletion to fake.Clientset.
func installFakeClusterReactors(client *fake.Clientset) {
	client.PrependReactor("list", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		listAct := action.(k8stesting.ListAction)
		reqField := listAct.GetListRestrictions().Fields
		rawObj, err := client.Tracker().List(corev1.SchemeGroupVersion.WithResource("pods"), corev1.SchemeGroupVersion.WithKind("Pod"), listAct.GetNamespace())
		if err != nil {
			return true, nil, err
		}
		podList := rawObj.(*corev1.PodList)
		if reqField == nil || reqField.Empty() {
			return true, podList, nil
		}
		filtered := &corev1.PodList{}
		for _, p := range podList.Items {
			if reqField.Matches(nodeFieldSet(p.Spec.NodeName)) {
				filtered.Items = append(filtered.Items, p)
			}
		}
		return true, filtered, nil
	})
	client.PrependReactor("create", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		if action.GetSubresource() != "eviction" {
			return false, nil, nil
		}
		createAct := action.(k8stesting.CreateAction)
		obj := createAct.GetObject().(metav1.Object)
		_ = client.Tracker().Delete(corev1.SchemeGroupVersion.WithResource("pods"), obj.GetNamespace(), obj.GetName())
		return true, createAct.GetObject(), nil
	})
}

type nodeFieldSet string

func (n nodeFieldSet) Has(field string) bool   { return field == "spec.nodeName" }
func (n nodeFieldSet) Get(field string) string { if field == "spec.nodeName" { return string(n) }; return "" }

func seedNode(name, kubeVer, runtimeVer string, unschedulable bool) *corev1.Node {
	return &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec:       corev1.NodeSpec{Unschedulable: unschedulable},
		Status: corev1.NodeStatus{
			Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}},
			NodeInfo: corev1.NodeSystemInfo{
				KubeletVersion:          kubeVer,
				ContainerRuntimeVersion: runtimeVer,
			},
		},
	}
}

func TestBuildRollingUpgradePlan(t *testing.T) {
	cfg := RollingUpgradeConfig{
		Masters:        []string{"m1", "m2", "m3"},
		Workers:        []string{"w1", "w2", "w3"},
		MaxUnavailable: 2,
		OldVars:        map[string]string{"etcd_version": "v3.5.2"},
		NewVars:        map[string]string{"etcd_version": "v3.5.6"},
	}
	steps := BuildRollingUpgradePlan(cfg)
	want := []string{
		"EnsureBackupETCD",
		"EnsureRollingEtcd:m1",
		"EnsureRollingEtcd:m2",
		"EnsureRollingEtcd:m3",
		"EnsureRollingMaster:m1",
		"EnsureRollingMaster:m2",
		"EnsureRollingMaster:m3",
		"EnsureRollingWorker:w1,w2",
		"EnsureRollingWorker:w3",
		"EnsureUpdateCertificates",
	}
	got := make([]string, len(steps))
	for i, s := range steps {
		got[i] = s.TaskName
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("plan mismatch:\n got: %v\nwant: %v", got, want)
	}
	if !steps[4].IsFirst || steps[5].IsFirst || steps[6].IsFirst {
		t.Fatalf("expected only m1 to have IsFirst=true")
	}

	// Same etcd version omits EnsureRollingEtcd steps.
	cfg.NewVars["etcd_version"] = "v3.5.2"
	noEtcdSteps := BuildRollingUpgradePlan(cfg)
	for _, s := range noEtcdSteps {
		if s.Kind == StepKindRollingEtcd {
			t.Fatalf("unexpected etcd upgrade step when version unchanged: %+v", s)
		}
	}
}

func TestRollingRunner_ExecuteUpgrade_HappyPathAndOrdering(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset(
		seedNode("m1", "v1.22.16", "containerd://1.6.0", false),
		seedNode("m2", "v1.22.16", "containerd://1.6.0", false),
		seedNode("w1", "v1.22.16", "containerd://1.6.0", false),
		seedNode("w2", "v1.22.16", "containerd://1.6.0", false),
		seedNode("w3", "v1.22.16", "containerd://1.6.0", true), // pre-cordoned!
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:            "app-1",
				Namespace:       "default",
				UID:             "u-app-1",
				OwnerReferences: []metav1.OwnerReference{{Kind: "ReplicaSet", Name: "app"}},
			},
			Spec:   corev1.PodSpec{NodeName: "w1"},
			Status: corev1.PodStatus{Phase: corev1.PodRunning},
		},
	)
	installFakeClusterReactors(client)

	var mu sync.Mutex
	var calls []recordedCall
	backupCalls := 0

	runner := &RollingRunner{
		KubeClient: client,
		Writer:     &bytes.Buffer{},
		BackupRunner: func(k kobe.Interface, writer io.Writer) error {
			backupCalls++
			return nil
		},
		KobeFactory: func(targets []string, extraVars map[string]string) kobe.Interface {
			return &recordingKobe{
				targets:   targets,
				extraVars: extraVars,
				onRun: func(call recordedCall) error {
					mu.Lock()
					calls = append(calls, call)
					mu.Unlock()
					// Verify workers are already cordoned & drained before node upgrade playbook runs.
					if call.Playbook == constant.PlaybookUpgradeRollingNode {
						for _, nodeName := range call.Targets {
							n, err := client.CoreV1().Nodes().Get(ctx, nodeName, metav1.GetOptions{})
							if err != nil {
								return err
							}
							if call.ExtraVars["upgrade_node_role"] == "worker" && !n.Spec.Unschedulable {
								return errors.New("worker " + nodeName + " was not cordoned before upgrade playbook")
							}
							// Simulate kubelet upgrade to target version
							n.Status.NodeInfo.KubeletVersion = call.ExtraVars["kube_upgrade_version"]
							if _, err := client.CoreV1().Nodes().Update(ctx, n, metav1.UpdateOptions{}); err != nil {
								return err
							}
						}
					}
					return nil
				},
			}
		},
	}

	cfg := RollingUpgradeConfig{
		ClusterName:      "prod",
		CurrentVersion:   "v1.22.16-ko1",
		TargetVersion:    "v1.23.17-ko1",
		RuntimeType:      "containerd",
		OldVars:          map[string]string{"etcd_version": "v3.5.2", "containerd_version": "1.6.0"},
		NewVars:          map[string]string{"etcd_version": "v3.5.6", "containerd_version": "1.6.28"},
		Masters:          []string{"m1", "m2"},
		Workers:          []string{"w1", "w2", "w3"},
		MaxUnavailable:   2,
		DrainOptions:     clusterUtil.DrainOptions{Timeout: 3 * time.Second, PollInterval: 5 * time.Millisecond, IgnoreDaemonSets: true, DeleteEmptyDirData: true},
		NodeReadyTimeout: 3 * time.Second,
		NodePollInterval: 5 * time.Millisecond,
	}

	details, err := runner.ExecuteUpgrade(ctx, cfg, nil)
	if err != nil {
		t.Fatalf("ExecuteUpgrade failed: %v", err)
	}
	if backupCalls != 1 {
		t.Fatalf("expected 1 backup call, got %d", backupCalls)
	}
	for _, d := range details {
		if d.Status != constant.TaskLogStatusSuccess {
			t.Fatalf("expected step %s SUCCESS, got %s", d.Task, d.Status)
		}
	}

	// Verify playbook call sequence: 2 etcd + 2 masters + 2 worker batches + 1 certs = 7 playbook calls
	if len(calls) != 7 {
		t.Fatalf("expected 7 playbook calls, got %d: %+v", len(calls), calls)
	}
	if calls[0].Playbook != constant.PlaybookUpgradeRollingEtcd || !reflect.DeepEqual(calls[0].Targets, []string{"m1"}) {
		t.Fatalf("unexpected call[0]: %+v", calls[0])
	}
	if calls[2].ExtraVars["upgrade_node_role"] != "first-master" || !reflect.DeepEqual(calls[2].Targets, []string{"m1"}) {
		t.Fatalf("expected first-master role on m1, got %+v", calls[2])
	}
	if calls[3].ExtraVars["upgrade_node_role"] != "master" || !reflect.DeepEqual(calls[3].Targets, []string{"m2"}) {
		t.Fatalf("expected master role on m2, got %+v", calls[3])
	}
	if !reflect.DeepEqual(calls[4].Targets, []string{"w1", "w2"}) {
		t.Fatalf("expected worker batch [w1 w2], got %v", calls[4].Targets)
	}

	// Verify w1 & w2 are uncordoned after upgrade, while pre-cordoned w3 stays cordoned!
	nW1, _ := client.CoreV1().Nodes().Get(ctx, "w1", metav1.GetOptions{})
	nW3, _ := client.CoreV1().Nodes().Get(ctx, "w3", metav1.GetOptions{})
	if nW1.Spec.Unschedulable {
		t.Fatalf("expected w1 to be uncordoned after upgrade")
	}
	if !nW3.Spec.Unschedulable {
		t.Fatalf("expected pre-cordoned w3 to remain cordoned after upgrade")
	}
}

func TestRollingRunner_ExecuteUpgrade_PauseAndCheckpointResume(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset(
		seedNode("m1", "v1.22.16", "containerd://1.6.0", false),
		seedNode("w1", "v1.22.16", "containerd://1.6.0", false),
		seedNode("w2", "v1.22.16", "containerd://1.6.0", false),
	)
	installFakeClusterReactors(client)

	failW2 := true
	var runHistory []string
	backupCalls := 0

	runner := &RollingRunner{
		KubeClient: client,
		Writer:     &bytes.Buffer{},
		BackupRunner: func(k kobe.Interface, writer io.Writer) error {
			backupCalls++
			return nil
		},
		KobeFactory: func(targets []string, extraVars map[string]string) kobe.Interface {
			return &recordingKobe{
				targets:   targets,
				extraVars: extraVars,
				onRun: func(call recordedCall) error {
					runHistory = append(runHistory, call.Playbook+":"+strings.Join(call.Targets, ","))
					if failW2 && len(call.Targets) == 1 && call.Targets[0] == "w2" {
						return errors.New("simulated ssh failure on w2")
					}
					if call.Playbook == constant.PlaybookUpgradeRollingNode {
						for _, nodeName := range call.Targets {
							n, _ := client.CoreV1().Nodes().Get(ctx, nodeName, metav1.GetOptions{})
							n.Status.NodeInfo.KubeletVersion = call.ExtraVars["kube_upgrade_version"]
							_, _ = client.CoreV1().Nodes().Update(ctx, n, metav1.UpdateOptions{})
						}
					}
					return nil
				},
			}
		},
	}

	cfg := RollingUpgradeConfig{
		ClusterName:      "prod",
		CurrentVersion:   "v1.22.16-ko1",
		TargetVersion:    "v1.23.17-ko1",
		RuntimeType:      "containerd",
		OldVars:          map[string]string{"etcd_version": "v3.5.2"},
		NewVars:          map[string]string{"etcd_version": "v3.5.2"},
		Masters:          []string{"m1"},
		Workers:          []string{"w1", "w2"},
		MaxUnavailable:   1,
		DrainOptions:     clusterUtil.DrainOptions{Timeout: 2 * time.Second, PollInterval: 5 * time.Millisecond, IgnoreDaemonSets: true, DeleteEmptyDirData: true},
		NodeReadyTimeout: 2 * time.Second,
		NodePollInterval: 5 * time.Millisecond,
	}

	// First attempt fails on w2 and pauses before certificates.
	savedDetails, err := runner.ExecuteUpgrade(ctx, cfg, nil)
	if err == nil || !strings.Contains(err.Error(), "simulated ssh failure on w2") {
		t.Fatalf("expected failure on w2, got %v", err)
	}
	if savedDetails[3].Status != constant.TaskLogStatusFailed || savedDetails[4].Status != constant.StatusWaiting {
		t.Fatalf("expected w2 FAILED and certs Waiting, got: %+v", savedDetails)
	}

	// Resume from savedDetails after fixing w2: backup, m1, w1 must all be skipped!
	failW2 = false
	runHistory = nil
	resumedDetails, err := runner.ExecuteUpgrade(ctx, cfg, savedDetails)
	if err != nil {
		t.Fatalf("resumed ExecuteUpgrade failed: %v", err)
	}
	if backupCalls != 1 {
		t.Fatalf("backup should NOT re-run on resume; expected 1 total, got %d", backupCalls)
	}
	wantResumeRuns := []string{
		constant.PlaybookUpgradeRollingNode + ":w2",
		"05-certificates.yml:m1,w1,w2",
	}
	if !reflect.DeepEqual(runHistory, wantResumeRuns) {
		t.Fatalf("unexpected resume playbook runs:\n got: %v\nwant: %v", runHistory, wantResumeRuns)
	}
	for _, d := range resumedDetails {
		if d.Status != constant.TaskLogStatusSuccess {
			t.Fatalf("expected %s SUCCESS after resume, got %s", d.Task, d.Status)
		}
	}
	// Verify w2 (which was cordoned during attempt 1 before failing) is cleanly uncordoned after resume!
	nW2, _ := client.CoreV1().Nodes().Get(ctx, "w2", metav1.GetOptions{})
	if nW2.Spec.Unschedulable {
		t.Fatalf("expected w2 to be uncordoned after resumed rolling upgrade")
	}
	if _, hasMarker := nW2.Annotations[clusterUtil.RollingCordonedAnnotation]; hasMarker {
		t.Fatalf("expected rolling-cordoned annotation to be cleaned from w2")
	}
}

func TestRollingRunner_ExecuteRuntimeMigrate_HappyPathAndResume(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset(
		seedNode("m1", "v1.23.17", "docker://20.10.24", false),
		seedNode("w1", "v1.23.17", "docker://20.10.24", false),
		seedNode("w2", "v1.23.17", "docker://20.10.24", false),
	)
	installFakeClusterReactors(client)

	failM1 := true
	var migratedOrder []string
	backupCalls := 0

	runner := &RollingRunner{
		KubeClient: client,
		Writer:     &bytes.Buffer{},
		BackupRunner: func(k kobe.Interface, writer io.Writer) error {
			backupCalls++
			return nil
		},
		KobeFactory: func(targets []string, extraVars map[string]string) kobe.Interface {
			return &recordingKobe{
				targets:   targets,
				extraVars: extraVars,
				onRun: func(call recordedCall) error {
					if call.Playbook != constant.PlaybookMigrateRuntime {
						return errors.New("unexpected playbook: " + call.Playbook)
					}
					migratedOrder = append(migratedOrder, strings.Join(call.Targets, ","))
					if failM1 && len(call.Targets) == 1 && call.Targets[0] == "m1" {
						return errors.New("transient master error")
					}
					for _, nodeName := range call.Targets {
						n, _ := client.CoreV1().Nodes().Get(ctx, nodeName, metav1.GetOptions{})
						n.Status.NodeInfo.ContainerRuntimeVersion = "containerd://" + call.ExtraVars["containerd_version"]
						_, _ = client.CoreV1().Nodes().Update(ctx, n, metav1.UpdateOptions{})
					}
					return nil
				},
			}
		},
	}

	cfg := RuntimeMigrateConfig{
		ClusterName:       "prod",
		ClusterVersion:    "v1.23.17-ko1",
		ContainerdVersion: "1.6.28",
		Masters:           []string{"m1"},
		Workers:           []string{"w1", "w2"},
		MaxUnavailable:    2,
		DrainOptions:      clusterUtil.DrainOptions{Timeout: 2 * time.Second, PollInterval: 5 * time.Millisecond, IgnoreDaemonSets: true, DeleteEmptyDirData: true},
		NodeReadyTimeout:  2 * time.Second,
		NodePollInterval:  5 * time.Millisecond,
	}

	// First run migrates workers first, then pauses on m1 failure.
	saved, err := runner.ExecuteRuntimeMigrate(ctx, cfg, nil)
	if err == nil || !strings.Contains(err.Error(), "transient master error") {
		t.Fatalf("expected transient master error, got %v", err)
	}
	if !reflect.DeepEqual(migratedOrder, []string{"w1,w2", "m1"}) {
		t.Fatalf("expected workers migrated before master, got %v", migratedOrder)
	}

	// Resume migrates ONLY m1.
	failM1 = false
	migratedOrder = nil
	finalDetails, err := runner.ExecuteRuntimeMigrate(ctx, cfg, saved)
	if err != nil {
		t.Fatalf("resume runtime migrate failed: %v", err)
	}
	if backupCalls != 1 {
		t.Fatalf("expected backup only once across resume, got %d", backupCalls)
	}
	if !reflect.DeepEqual(migratedOrder, []string{"m1"}) {
		t.Fatalf("expected only m1 on resume, got %v", migratedOrder)
	}
	for _, d := range finalDetails {
		if d.Status != constant.TaskLogStatusSuccess {
			t.Fatalf("expected %s SUCCESS, got %s", d.Task, d.Status)
		}
	}
	// Verify cri-socket annotation and uncordoned state on all nodes.
	for _, name := range []string{"m1", "w1", "w2"} {
		n, _ := client.CoreV1().Nodes().Get(ctx, name, metav1.GetOptions{})
		if n.Annotations[clusterUtil.KubeadmCRISocketAnnotation] != clusterUtil.ContainerdCRISocket {
			t.Fatalf("expected cri-socket annotation on %s, got %q", name, n.Annotations[clusterUtil.KubeadmCRISocketAnnotation])
		}
		if n.Spec.Unschedulable {
			t.Fatalf("expected %s to be uncordoned after migration", name)
		}
	}
}

func TestExtractClusterRoles(t *testing.T) {
	c := model.Cluster{
		Nodes: []model.ClusterNode{
			{Name: "m1", Role: constant.NodeRoleNameMaster, Status: constant.StatusRunning},
			{Name: "m1", Role: constant.NodeRoleNameWorker, Status: constant.StatusRunning},
			{Name: "w1", Role: constant.NodeRoleNameWorker, Status: constant.StatusRunning},
			{Name: "w2", Role: constant.NodeRoleNameWorker, Status: constant.StatusFailed},
		},
	}
	masters, workers := ExtractClusterRoles(c)
	if !reflect.DeepEqual(masters, []string{"m1"}) {
		t.Fatalf("unexpected masters: %v", masters)
	}
	if !reflect.DeepEqual(workers, []string{"w1"}) {
		t.Fatalf("unexpected workers (should exclude dual-role m1 and failed w2): %v", workers)
	}
}

func TestRollingRunner_PreservesFirstMasterCustomizationsAndAllowCgroupV1(t *testing.T) {
	ctx := context.Background()
	edgeExclusion := &corev1.Affinity{
		NodeAffinity: &corev1.NodeAffinity{
			RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{
				NodeSelectorTerms: []corev1.NodeSelectorTerm{{
					MatchExpressions: []corev1.NodeSelectorRequirement{{
						Key:      "node-role.kubernetes.io/edge",
						Operator: corev1.NodeSelectorOpDoesNotExist,
					}},
				}},
			},
		},
	}
	client := fake.NewSimpleClientset(
		seedNode("m1", "v1.34.13", "containerd://2.0.14", false),
		&appsv1.DaemonSet{
			ObjectMeta: metav1.ObjectMeta{Name: "kube-proxy", Namespace: "kube-system"},
			Spec: appsv1.DaemonSetSpec{
				Template: corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{Affinity: edgeExclusion.DeepCopy()},
				},
			},
		},
		&corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: "kubelet-config", Namespace: "kube-system"},
			Data: map[string]string{
				"kubelet": "apiVersion: kubelet.config.k8s.io/v1beta1\nkind: KubeletConfiguration\nserializeImagePulls: false\n",
			},
		},
	)

	var seenAllowCgroupV1 string
	runner := &RollingRunner{
		KubeClient: client,
		Writer:     &bytes.Buffer{},
		BackupRunner: func(k kobe.Interface, writer io.Writer) error {
			return nil
		},
		KobeFactory: func(targets []string, extraVars map[string]string) kobe.Interface {
			return &recordingKobe{
				targets:   targets,
				extraVars: extraVars,
				onRun: func(call recordedCall) error {
					if call.Playbook == constant.PlaybookUpgradeRollingNode && call.ExtraVars["upgrade_node_role"] == "first-master" {
						seenAllowCgroupV1 = call.ExtraVars["allow_cgroup_v1"]
						// Simulate kubeadm upgrade apply wiping kube-proxy affinity and kubelet-config overrides
						ds, _ := client.AppsV1().DaemonSets("kube-system").Get(ctx, "kube-proxy", metav1.GetOptions{})
						ds.Spec.Template.Spec.Affinity = nil
						_, _ = client.AppsV1().DaemonSets("kube-system").Update(ctx, ds, metav1.UpdateOptions{})

						cm, _ := client.CoreV1().ConfigMaps("kube-system").Get(ctx, "kubelet-config", metav1.GetOptions{})
						cm.Data["kubelet"] = "apiVersion: kubelet.config.k8s.io/v1beta1\nkind: KubeletConfiguration\nserializeImagePulls: true\n"
						_, _ = client.CoreV1().ConfigMaps("kube-system").Update(ctx, cm, metav1.UpdateOptions{})

						// Simulate kubelet upgrading to v1.35.12
						n, _ := client.CoreV1().Nodes().Get(ctx, "m1", metav1.GetOptions{})
						n.Status.NodeInfo.KubeletVersion = "v1.35.12"
						_, _ = client.CoreV1().Nodes().Update(ctx, n, metav1.UpdateOptions{})
					}
					return nil
				},
			}
		},
	}

	cfg := RollingUpgradeConfig{
		ClusterName:      "prod",
		CurrentVersion:   "v1.34.13-ko1",
		TargetVersion:    "v1.35.12-ko1",
		RuntimeType:      "containerd",
		OldVars:          map[string]string{"etcd_version": "v3.6.5", "containerd_version": "2.0.14"},
		NewVars:          map[string]string{"etcd_version": "v3.6.5", "containerd_version": "2.3.8"},
		Masters:          []string{"m1"},
		AllowCgroupV1:    true,
		NodeReadyTimeout: 2 * time.Second,
		NodePollInterval: 5 * time.Millisecond,
	}

	if _, err := runner.ExecuteUpgrade(ctx, cfg, nil); err != nil {
		t.Fatalf("ExecuteUpgrade failed: %v", err)
	}
	if seenAllowCgroupV1 != "true" {
		t.Fatalf("expected allow_cgroup_v1=true passed to playbook, got %q", seenAllowCgroupV1)
	}

	ds, err := client.AppsV1().DaemonSets("kube-system").Get(ctx, "kube-proxy", metav1.GetOptions{})
	if err != nil || ds.Spec.Template.Spec.Affinity == nil {
		t.Fatalf("expected kube-proxy custom affinity to be restored after first-master upgrade, got %+v (err=%v)", ds, err)
	}
	if !reflect.DeepEqual(ds.Spec.Template.Spec.Affinity, edgeExclusion) {
		t.Fatalf("restored kube-proxy affinity mismatch:\n got: %+v\nwant: %+v", ds.Spec.Template.Spec.Affinity, edgeExclusion)
	}

	cm, err := client.CoreV1().ConfigMaps("kube-system").Get(ctx, "kubelet-config", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get kubelet-config failed: %v", err)
	}
	kubeletData := cm.Data["kubelet"]
	if !strings.Contains(kubeletData, "serializeImagePulls: false") {
		t.Fatalf("expected serializeImagePulls: false restored in kubelet-config, got:\n%s", kubeletData)
	}
	if !strings.Contains(kubeletData, "failCgroupV1: false") {
		t.Fatalf("expected failCgroupV1: false persisted in kubelet-config for K8s >= 1.35 allowCgroupV1, got:\n%s", kubeletData)
	}
}

func TestRestoreFirstMasterCustomizations_NonNilOverwrittenAffinity(t *testing.T) {
	ctx := context.Background()
	edgeExclusion := &corev1.Affinity{
		NodeAffinity: &corev1.NodeAffinity{
			RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{
				NodeSelectorTerms: []corev1.NodeSelectorTerm{{
					MatchExpressions: []corev1.NodeSelectorRequirement{{
						Key:      "node-role.kubernetes.io/edge",
						Operator: corev1.NodeSelectorOpDoesNotExist,
					}},
				}},
			},
		},
	}

	cases := []struct {
		name           string
		afterUpgrade   *corev1.Affinity
		expectRestored bool
	}{
		{
			name:           "nil affinity",
			afterUpgrade:   nil,
			expectRestored: true,
		},
		{
			name:           "empty non-nil affinity struct (kubeadm v1.29+)",
			afterUpgrade:   &corev1.Affinity{},
			expectRestored: true,
		},
		{
			name: "overwritten with default nodeAffinity",
			afterUpgrade: &corev1.Affinity{
				NodeAffinity: &corev1.NodeAffinity{
					RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{
						NodeSelectorTerms: []corev1.NodeSelectorTerm{{
							MatchExpressions: []corev1.NodeSelectorRequirement{{
								Key:      "kubernetes.io/os",
								Operator: corev1.NodeSelectorOpIn,
								Values:   []string{"linux"},
							}},
						}},
					},
				},
			},
			expectRestored: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := fake.NewSimpleClientset(&appsv1.DaemonSet{
				ObjectMeta: metav1.ObjectMeta{Name: "kube-proxy", Namespace: "kube-system"},
				Spec: appsv1.DaemonSetSpec{
					Template: corev1.PodTemplateSpec{
						Spec: corev1.PodSpec{Affinity: edgeExclusion.DeepCopy()},
					},
				},
			})

			var logs []string
			logf := func(format string, args ...interface{}) {
				logs = append(logs, format)
			}

			snap := snapshotFirstMasterCustomizations(ctx, client, logf)
			if snap.kubeProxyAffinity == nil {
				t.Fatalf("expected kube-proxy affinity to be snapshotted")
			}

			// Simulate kubeadm upgrade apply overwriting kube-proxy affinity
			ds, err := client.AppsV1().DaemonSets("kube-system").Get(ctx, "kube-proxy", metav1.GetOptions{})
			if err != nil {
				t.Fatalf("get kube-proxy failed: %v", err)
			}
			ds.Spec.Template.Spec.Affinity = tc.afterUpgrade
			if _, err := client.AppsV1().DaemonSets("kube-system").Update(ctx, ds, metav1.UpdateOptions{}); err != nil {
				t.Fatalf("update kube-proxy failed: %v", err)
			}

			restoreFirstMasterCustomizations(ctx, client, snap, false, logf)

			got, err := client.AppsV1().DaemonSets("kube-system").Get(ctx, "kube-proxy", metav1.GetOptions{})
			if err != nil {
				t.Fatalf("get restored kube-proxy failed: %v", err)
			}
			if !reflect.DeepEqual(got.Spec.Template.Spec.Affinity, edgeExclusion) {
				t.Fatalf("expected affinity restored to edgeExclusion:\n got: %+v\nwant: %+v", got.Spec.Template.Spec.Affinity, edgeExclusion)
			}
		})
	}
}

func TestRollingRunner_RestoresKubeProxyAffinityAfterEveryMaster(t *testing.T) {
	ctx := context.Background()
	edgeExclusion := &corev1.Affinity{
		NodeAffinity: &corev1.NodeAffinity{
			RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{
				NodeSelectorTerms: []corev1.NodeSelectorTerm{{
					MatchExpressions: []corev1.NodeSelectorRequirement{{
						Key:      "node-role.kubernetes.io/edge",
						Operator: corev1.NodeSelectorOpDoesNotExist,
					}},
				}},
			},
		},
	}

	client := fake.NewSimpleClientset(
		seedNode("m1", "v1.36.8", "containerd://2.3.8", false),
		seedNode("m2", "v1.36.8", "containerd://2.3.8", false),
		seedNode("m3", "v1.36.8", "containerd://2.3.8", false),
		&appsv1.DaemonSet{
			ObjectMeta: metav1.ObjectMeta{Name: "kube-proxy", Namespace: "kube-system"},
			Spec: appsv1.DaemonSetSpec{
				Template: corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{Affinity: edgeExclusion.DeepCopy()},
				},
			},
		},
		&corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{Name: "kubelet-config", Namespace: "kube-system"},
			Data: map[string]string{
				"kubelet": "apiVersion: kubelet.config.k8s.io/v1beta1\nkind: KubeletConfiguration\nserializeImagePulls: false\n",
			},
		},
	)

	runner := &RollingRunner{
		KubeClient: client,
		Writer:     &bytes.Buffer{},
		BackupRunner: func(k kobe.Interface, writer io.Writer) error {
			return nil
		},
		KobeFactory: func(targets []string, extraVars map[string]string) kobe.Interface {
			return &recordingKobe{
				targets:   targets,
				extraVars: extraVars,
				onRun: func(call recordedCall) error {
					if call.Playbook == constant.PlaybookUpgradeRollingNode {
						// Simulate kubeadm overwriting kube-proxy affinity on BOTH first-master (m1)
						// and the final control-plane node (m3), as observed on K8s >= 1.30.
						if len(call.Targets) == 1 && (call.Targets[0] == "m1" || call.Targets[0] == "m3") {
							ds, _ := client.AppsV1().DaemonSets("kube-system").Get(ctx, "kube-proxy", metav1.GetOptions{})
							ds.Spec.Template.Spec.Affinity = &corev1.Affinity{}
							_, _ = client.AppsV1().DaemonSets("kube-system").Update(ctx, ds, metav1.UpdateOptions{})
						}
						for _, nodeName := range call.Targets {
							n, _ := client.CoreV1().Nodes().Get(ctx, nodeName, metav1.GetOptions{})
							n.Status.NodeInfo.KubeletVersion = call.ExtraVars["kube_upgrade_version"]
							_, _ = client.CoreV1().Nodes().Update(ctx, n, metav1.UpdateOptions{})
						}
					}
					return nil
				},
			}
		},
	}

	cfg := RollingUpgradeConfig{
		ClusterName:      "kofct",
		CurrentVersion:   "v1.36.8-ko1",
		TargetVersion:    "v1.37.4-ko1",
		RuntimeType:      "containerd",
		OldVars:          map[string]string{"etcd_version": "v3.6.8", "containerd_version": "2.3.8"},
		NewVars:          map[string]string{"etcd_version": "v3.6.8", "containerd_version": "2.3.8"},
		Masters:          []string{"m1", "m2", "m3"},
		AllowCgroupV1:    true,
		NodeReadyTimeout: 2 * time.Second,
		NodePollInterval: 5 * time.Millisecond,
	}

	if _, err := runner.ExecuteUpgrade(ctx, cfg, nil); err != nil {
		t.Fatalf("ExecuteUpgrade failed: %v", err)
	}

	ds, err := client.AppsV1().DaemonSets("kube-system").Get(ctx, "kube-proxy", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get kube-proxy failed: %v", err)
	}
	if !reflect.DeepEqual(ds.Spec.Template.Spec.Affinity, edgeExclusion) {
		t.Fatalf("expected kube-proxy affinity restored after final master m3:\n got: %+v\nwant: %+v", ds.Spec.Template.Spec.Affinity, edgeExclusion)
	}
}
