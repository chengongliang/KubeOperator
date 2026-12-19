package cluster

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func makeReadyNode(name, kubeletVer, runtimeVer string, unschedulable bool) *corev1.Node {
	return &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Name: name,
		},
		Spec: corev1.NodeSpec{
			Unschedulable: unschedulable,
		},
		Status: corev1.NodeStatus{
			Conditions: []corev1.NodeCondition{
				{Type: corev1.NodeReady, Status: corev1.ConditionTrue},
			},
			NodeInfo: corev1.NodeSystemInfo{
				KubeletVersion:          kubeletVer,
				ContainerRuntimeVersion: runtimeVer,
			},
		},
	}
}

func TestSetNodeSchedulable_PreservesPreviousState(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset(
		makeReadyNode("w1", "v1.22.16", "docker://20.10.12", false),
		makeReadyNode("w2", "v1.22.16", "docker://20.10.12", true),
	)

	prev, err := SetNodeSchedulable(ctx, client, "w1", true)
	if err != nil {
		t.Fatalf("cordon w1 failed: %v", err)
	}
	if prev {
		t.Fatalf("expected w1 previous unschedulable=false, got true")
	}
	n1, _ := client.CoreV1().Nodes().Get(ctx, "w1", metav1.GetOptions{})
	if !n1.Spec.Unschedulable {
		t.Fatalf("expected w1 to be unschedulable")
	}

	// Pre-cordoned node returns prev=true and stays cordoned.
	prev2, err := SetNodeSchedulable(ctx, client, "w2", true)
	if err != nil {
		t.Fatalf("cordon w2 failed: %v", err)
	}
	if !prev2 {
		t.Fatalf("expected w2 previous unschedulable=true, got false")
	}

	// Uncordon w1 restores schedulable.
	prev, err = SetNodeSchedulable(ctx, client, "w1", false)
	if err != nil {
		t.Fatalf("uncordon w1 failed: %v", err)
	}
	if !prev {
		t.Fatalf("expected w1 previous unschedulable=true before uncordon")
	}
	n1, _ = client.CoreV1().Nodes().Get(ctx, "w1", metav1.GetOptions{})
	if n1.Spec.Unschedulable {
		t.Fatalf("expected w1 to be schedulable after uncordon")
	}
}

func TestDrainNode_SkipsSystemPodsAndEvictsWorkloads(t *testing.T) {
	ctx := context.Background()
	mirrorPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:        "kube-apiserver-m1",
			Namespace:   "kube-system",
			UID:         types.UID("uid-mirror"),
			Annotations: map[string]string{MirrorPodAnnotationKey: "hash"},
		},
		Spec:   corev1.PodSpec{NodeName: "node-1"},
		Status: corev1.PodStatus{Phase: corev1.PodRunning},
	}
	dsPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "calico-node-abc",
			Namespace: "kube-system",
			UID:       types.UID("uid-ds"),
			OwnerReferences: []metav1.OwnerReference{
				{Kind: "DaemonSet", Name: "calico-node"},
			},
		},
		Spec:   corev1.PodSpec{NodeName: "node-1"},
		Status: corev1.PodStatus{Phase: corev1.PodRunning},
	}
	completedPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "init-job-1",
			Namespace: "default",
			UID:       types.UID("uid-done"),
		},
		Spec:   corev1.PodSpec{NodeName: "node-1"},
		Status: corev1.PodStatus{Phase: corev1.PodSucceeded},
	}
	juicefsMountPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:       "juicefs-node-1-pvc-abc",
			Namespace:  "devops",
			UID:        types.UID("uid-jfs"),
			Labels:     map[string]string{"app.kubernetes.io/name": "juicefs-mount"},
			Finalizers: []string{"juicefs.com/finalizer"},
		},
		Spec:   corev1.PodSpec{NodeName: "node-1"},
		Status: corev1.PodStatus{Phase: corev1.PodRunning},
	}
	workloadPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "web-0",
			Namespace: "default",
			UID:       types.UID("uid-web"),
			OwnerReferences: []metav1.OwnerReference{
				{Kind: "ReplicaSet", Name: "web-rs"},
			},
		},
		Spec: corev1.PodSpec{
			NodeName: "node-1",
			Volumes: []corev1.Volume{
				{Name: "cache", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
			},
		},
		Status: corev1.PodStatus{Phase: corev1.PodRunning},
	}

	client := fake.NewSimpleClientset(mirrorPod, dsPod, completedPod, juicefsMountPod, workloadPod)
	var evictedNames []string
	client.PrependReactor("create", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		if action.GetSubresource() != "eviction" {
			return false, nil, nil
		}
		createAct := action.(k8stesting.CreateAction)
		obj := createAct.GetObject().(metav1.Object)
		evictedNames = append(evictedNames, obj.GetNamespace()+"/"+obj.GetName())
		_ = client.Tracker().Delete(corev1.SchemeGroupVersion.WithResource("pods"), obj.GetNamespace(), obj.GetName())
		return true, createAct.GetObject(), nil
	})

	err := DrainNode(ctx, client, "node-1", DrainOptions{
		Timeout:            5 * time.Second,
		PollInterval:       10 * time.Millisecond,
		IgnoreDaemonSets:   true,
		DeleteEmptyDirData: true,
	})
	if err != nil {
		t.Fatalf("DrainNode failed: %v", err)
	}
	if len(evictedNames) != 1 || evictedNames[0] != "default/web-0" {
		t.Fatalf("expected only default/web-0 to be evicted, got %v", evictedNames)
	}
}

func TestDrainNode_BlocksOnStrictGuards(t *testing.T) {
	ctx := context.Background()
	unmanaged := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "standalone", Namespace: "default", UID: "u1"},
		Spec:       corev1.PodSpec{NodeName: "node-1"},
		Status:     corev1.PodStatus{Phase: corev1.PodRunning},
	}
	emptyDirPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "scratch",
			Namespace: "default",
			UID:       "u2",
			OwnerReferences: []metav1.OwnerReference{
				{Kind: "ReplicaSet", Name: "rs"},
			},
		},
		Spec: corev1.PodSpec{
			NodeName: "node-1",
			Volumes:  []corev1.Volume{{Name: "tmp", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}}},
		},
		Status: corev1.PodStatus{Phase: corev1.PodRunning},
	}
	dsPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:            "ds-pod",
			Namespace:       "kube-system",
			UID:             "u3",
			OwnerReferences: []metav1.OwnerReference{{Kind: "DaemonSet", Name: "ds"}},
		},
		Spec:   corev1.PodSpec{NodeName: "node-1"},
		Status: corev1.PodStatus{Phase: corev1.PodRunning},
	}

	client := fake.NewSimpleClientset(unmanaged, emptyDirPod, dsPod)
	err := DrainNode(ctx, client, "node-1", DrainOptions{
		Timeout:            2 * time.Second,
		PollInterval:       10 * time.Millisecond,
		IgnoreDaemonSets:   false,
		DeleteEmptyDirData: false,
		Force:              false,
	})
	if err == nil {
		t.Fatalf("expected strict drain to be blocked, got nil")
	}
	for _, want := range []string{"daemonset pod", "uses emptyDir", "unmanaged standalone pod"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("expected error to contain %q, got: %v", want, err)
		}
	}
}

func TestDrainNode_RetriesOnPDB429UntilEvicted(t *testing.T) {
	ctx := context.Background()
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:            "db-0",
			Namespace:       "prod",
			UID:             "uid-db",
			OwnerReferences: []metav1.OwnerReference{{Kind: "StatefulSet", Name: "db"}},
		},
		Spec:   corev1.PodSpec{NodeName: "node-1"},
		Status: corev1.PodStatus{Phase: corev1.PodRunning},
	}

	client := fake.NewSimpleClientset(pod)
	var attempts int32
	client.PrependReactor("create", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		if action.GetSubresource() != "eviction" {
			return false, nil, nil
		}
		n := atomic.AddInt32(&attempts, 1)
		if n < 3 {
			return true, nil, apierrors.NewTooManyRequests("Cannot evict pod as it would violate the pod's disruption budget", 1)
		}
		createAct := action.(k8stesting.CreateAction)
		obj := createAct.GetObject().(metav1.Object)
		_ = client.Tracker().Delete(corev1.SchemeGroupVersion.WithResource("pods"), obj.GetNamespace(), obj.GetName())
		return true, createAct.GetObject(), nil
	})

	err := DrainNode(ctx, client, "node-1", DrainOptions{
		Timeout:            3 * time.Second,
		PollInterval:       10 * time.Millisecond,
		IgnoreDaemonSets:   true,
		DeleteEmptyDirData: true,
	})
	if err != nil {
		t.Fatalf("expected drain to succeed after PDB retries, got: %v", err)
	}
	if got := atomic.LoadInt32(&attempts); got != 3 {
		t.Fatalf("expected 3 eviction attempts (2 PDB 429 + 1 success), got %d", got)
	}
}

func TestWaitNodeReadyAndVersion_AndRuntime_AndCRISocket(t *testing.T) {
	ctx := context.Background()
	node := &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: "w1"},
		Status: corev1.NodeStatus{
			Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionFalse}},
			NodeInfo: corev1.NodeSystemInfo{
				KubeletVersion:          "v1.22.16",
				ContainerRuntimeVersion: "docker://20.10.12",
			},
		},
	}
	client := fake.NewSimpleClientset(node)

	go func() {
		time.Sleep(25 * time.Millisecond)
		n, err := client.CoreV1().Nodes().Get(ctx, "w1", metav1.GetOptions{})
		if err != nil {
			return
		}
		n.Status.Conditions = []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}}
		n.Status.NodeInfo.KubeletVersion = "v1.23.17"
		n.Status.NodeInfo.ContainerRuntimeVersion = "containerd://1.6.28"
		_, _ = client.CoreV1().Nodes().Update(ctx, n, metav1.UpdateOptions{})
	}()

	if err := WaitNodeReadyAndVersion(ctx, client, "w1", "v1.23.17", 2*time.Second, 10*time.Millisecond); err != nil {
		t.Fatalf("WaitNodeReadyAndVersion failed: %v", err)
	}
	if err := WaitNodeContainerRuntime(ctx, client, "w1", "containerd://", 2*time.Second, 10*time.Millisecond); err != nil {
		t.Fatalf("WaitNodeContainerRuntime failed: %v", err)
	}
	if err := SetNodeCRISocketAnnotation(ctx, client, "w1", ContainerdCRISocket); err != nil {
		t.Fatalf("SetNodeCRISocketAnnotation failed: %v", err)
	}
	updated, _ := client.CoreV1().Nodes().Get(ctx, "w1", metav1.GetOptions{})
	if got := updated.Annotations[KubeadmCRISocketAnnotation]; got != ContainerdCRISocket {
		t.Fatalf("expected cri-socket annotation %q, got %q", ContainerdCRISocket, got)
	}
}

func TestCordonAndUncordonForRolling_DistinguishesOwnVsPreExisting(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset(
		makeReadyNode("w-normal", "v1.22.16", "docker://20.10.12", false),
		makeReadyNode("w-manual", "v1.22.16", "docker://20.10.12", true),
	)

	// First cordon of a normal node sets annotation and returns wasPreCordoned=false.
	wasPre, err := CordonNodeForRolling(ctx, client, "w-normal")
	if err != nil || wasPre {
		t.Fatalf("first cordon w-normal: wasPre=%v err=%v", wasPre, err)
	}
	// Simulated retry/resume sees our annotation and STILL returns wasPreCordoned=false.
	wasPreRetry, err := CordonNodeForRolling(ctx, client, "w-normal")
	if err != nil || wasPreRetry {
		t.Fatalf("retry cordon w-normal: wasPre=%v err=%v", wasPreRetry, err)
	}
	if err := UncordonNodeAfterRolling(ctx, client, "w-normal", wasPreRetry); err != nil {
		t.Fatalf("uncordon w-normal failed: %v", err)
	}
	nNormal, _ := client.CoreV1().Nodes().Get(ctx, "w-normal", metav1.GetOptions{})
	if nNormal.Spec.Unschedulable {
		t.Fatalf("expected w-normal uncordoned after rolling resume")
	}
	if _, ok := nNormal.Annotations[RollingCordonedAnnotation]; ok {
		t.Fatalf("expected rolling-cordoned annotation removed from w-normal")
	}

	// Manually pre-cordoned node returns wasPreCordoned=true and stays cordoned.
	wasPreManual, err := CordonNodeForRolling(ctx, client, "w-manual")
	if err != nil || !wasPreManual {
		t.Fatalf("cordon w-manual: wasPre=%v err=%v", wasPreManual, err)
	}
	if err := UncordonNodeAfterRolling(ctx, client, "w-manual", wasPreManual); err != nil {
		t.Fatalf("uncordon w-manual failed: %v", err)
	}
	nManual, _ := client.CoreV1().Nodes().Get(ctx, "w-manual", metav1.GetOptions{})
	if !nManual.Spec.Unschedulable {
		t.Fatalf("expected manually cordoned w-manual to remain cordoned")
	}
}
