package adm

import (
	"context"
	"fmt"
	"io"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/KubeOperator/KubeOperator/pkg/constant"
	"github.com/KubeOperator/KubeOperator/pkg/dto"
	"github.com/KubeOperator/KubeOperator/pkg/model"
	"github.com/KubeOperator/KubeOperator/pkg/repository"
	"github.com/KubeOperator/KubeOperator/pkg/service/cluster/adm/facts"
	"github.com/KubeOperator/KubeOperator/pkg/service/cluster/adm/phases"
	"github.com/KubeOperator/KubeOperator/pkg/service/cluster/adm/phases/backup"
	"github.com/KubeOperator/KubeOperator/pkg/service/cluster/adm/phases/prepare"
	clusterUtil "github.com/KubeOperator/KubeOperator/pkg/util/cluster"
	"github.com/KubeOperator/KubeOperator/pkg/util/kobe"
	"github.com/KubeOperator/KubeOperator/pkg/util/ssh"
	versionUtil "github.com/KubeOperator/KubeOperator/pkg/util/version"
	"github.com/KubeOperator/kobe/api"
	uuid "github.com/satori/go.uuid"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// TargetKobeFactory constructs a kobe.Interface scoped to the given target hostnames
// (placed in the "upgrade-target" group) with optional extra inventory variables.
type TargetKobeFactory func(targets []string, extraVars map[string]string) kobe.Interface

// RollingStepKind identifies a step in the rolling upgrade or runtime migration plan.
type RollingStepKind string

const (
	StepKindBackupEtcd          RollingStepKind = "EnsureBackupETCD"
	StepKindRollingEtcd         RollingStepKind = "EnsureRollingEtcd"
	StepKindRollingMaster       RollingStepKind = "EnsureRollingMaster"
	StepKindRollingWorker       RollingStepKind = "EnsureRollingWorker"
	StepKindUpdateCertificates  RollingStepKind = "EnsureUpdateCertificates"
	StepKindMigrateWorker       RollingStepKind = "EnsureMigrateRuntimeWorker"
	StepKindMigrateMaster       RollingStepKind = "EnsureMigrateRuntimeMaster"
)

// RollingStep represents one checkpointed unit of work in a rolling plan.
type RollingStep struct {
	TaskName  string
	Kind      RollingStepKind
	Targets   []string
	IsFirst   bool // true for kube-master[0] (runs kubeadm upgrade apply)
}

// RollingUpgradeConfig holds the fully resolved parameters for a rolling upgrade run.
type RollingUpgradeConfig struct {
	ClusterName        string
	CurrentVersion     string
	TargetVersion      string
	RuntimeType        string
	OldVars            map[string]string
	NewVars            map[string]string
	Masters            []string
	Workers            []string
	MasterSSH          *ssh.Config
	MaxUnavailable     int
	DrainOptions       clusterUtil.DrainOptions
	SkipRuntimeUpgrade bool
	AllowCgroupV1      bool
	NodeReadyTimeout   time.Duration
	NodePollInterval   time.Duration
}

// RollingRunner executes a sequence of RollingSteps with per-step TaskLogDetail persistence
// so any failure pauses cleanly and subsequent retries resume from the exact failed step.
type RollingRunner struct {
	KobeFactory  TargetKobeFactory
	KubeClient   kubernetes.Interface
	Writer       io.Writer
	OnProgress   func(details []model.TaskLogDetail)
	BackupRunner func(k kobe.Interface, writer io.Writer) error
}

func (r *RollingRunner) logf(format string, args ...interface{}) {
	if r.Writer != nil {
		_, _ = fmt.Fprintf(r.Writer, format+"\n", args...)
	}
}

// BuildRollingUpgradePlan constructs the ordered checkpointed steps for a K8s rolling upgrade:
// BackupEtcd -> Etcd (serial 1 by 1 if newer) -> Masters (serial 1 by 1) -> Workers (batched) -> Certificates.
func BuildRollingUpgradePlan(cfg RollingUpgradeConfig) []RollingStep {
	var steps []RollingStep

	steps = append(steps, RollingStep{
		TaskName: string(StepKindBackupEtcd),
		Kind:     StepKindBackupEtcd,
		Targets:  cfg.Masters,
	})

	if versionUtil.IsNewerThan(cfg.NewVars["etcd_version"], cfg.OldVars["etcd_version"]) {
		for _, m := range cfg.Masters {
			steps = append(steps, RollingStep{
				TaskName: fmt.Sprintf("%s:%s", StepKindRollingEtcd, m),
				Kind:     StepKindRollingEtcd,
				Targets:  []string{m},
			})
		}
	}

	for i, m := range cfg.Masters {
		steps = append(steps, RollingStep{
			TaskName: fmt.Sprintf("%s:%s", StepKindRollingMaster, m),
			Kind:     StepKindRollingMaster,
			Targets:  []string{m},
			IsFirst:  i == 0,
		})
	}

	batchSize := cfg.MaxUnavailable
	if batchSize <= 0 {
		batchSize = 1
	}
	for i := 0; i < len(cfg.Workers); i += batchSize {
		end := i + batchSize
		if end > len(cfg.Workers) {
			end = len(cfg.Workers)
		}
		batch := append([]string(nil), cfg.Workers[i:end]...)
		steps = append(steps, RollingStep{
			TaskName: fmt.Sprintf("%s:%s", StepKindRollingWorker, strings.Join(batch, ",")),
			Kind:     StepKindRollingWorker,
			Targets:  batch,
		})
	}

	steps = append(steps, RollingStep{
		TaskName: string(StepKindUpdateCertificates),
		Kind:     StepKindUpdateCertificates,
		Targets:  append(append([]string(nil), cfg.Masters...), cfg.Workers...),
	})

	return steps
}

// ExecuteUpgrade runs (or resumes) a rolling Kubernetes upgrade plan.
// Existing SUCCESS steps in details are skipped automatically; execution resumes at the first
// pending/failed/running step.
func (r *RollingRunner) ExecuteUpgrade(ctx context.Context, cfg RollingUpgradeConfig, existingDetails []model.TaskLogDetail) ([]model.TaskLogDetail, error) {
	steps := BuildRollingUpgradePlan(cfg)
	details := reconcileDetails(existingDetails, steps)
	r.notify(details)

	targetKubeVersion := versionUtil.StripSuffix(cfg.TargetVersion)
	runtimeUpgradeNeeded := !cfg.SkipRuntimeUpgrade && isRuntimeUpgradeNeeded(cfg.RuntimeType, cfg.OldVars, cfg.NewVars)

	nodeTimeout := cfg.NodeReadyTimeout
	if nodeTimeout <= 0 {
		nodeTimeout = 5 * time.Minute
	}
	nodeInterval := cfg.NodePollInterval
	if nodeInterval <= 0 {
		nodeInterval = 5 * time.Second
	}

	var clusterSnap firstMasterCustomizations
	if r.KubeClient != nil {
		clusterSnap = snapshotFirstMasterCustomizations(ctx, r.KubeClient, r.logf)
	}

	for _, step := range steps {
		idx := findDetailIndex(details, step.TaskName)
		if idx >= 0 && details[idx].Status == constant.TaskLogStatusSuccess {
			r.logf("[rolling-upgrade] skip already completed step %s", step.TaskName)
			continue
		}

		markDetailRunning(details, idx)
		r.notify(details)

		var stepErr error
		switch step.Kind {
		case StepKindBackupEtcd:
			stepErr = r.runBackup(cfg)
		case StepKindRollingEtcd:
			stepErr = r.runRollingEtcd(cfg, step)
		case StepKindRollingMaster:
			stepErr = r.runRollingMaster(ctx, cfg, step, targetKubeVersion, runtimeUpgradeNeeded, nodeTimeout, nodeInterval, &clusterSnap)
		case StepKindRollingWorker:
			stepErr = r.runRollingWorkerBatch(ctx, cfg, step, targetKubeVersion, runtimeUpgradeNeeded, nodeTimeout, nodeInterval)
		case StepKindUpdateCertificates:
			stepErr = r.runUpdateCertificates(cfg, step)
		default:
			stepErr = fmt.Errorf("unknown rolling upgrade step kind: %s", step.Kind)
		}

		if stepErr != nil {
			markDetailFailed(details, idx, stepErr.Error())
			r.notify(details)
			r.logf("[rolling-upgrade] step %s FAILED (paused for recovery): %v", step.TaskName, stepErr)
			return details, stepErr
		}

		markDetailSuccess(details, idx)
		r.notify(details)
		r.logf("[rolling-upgrade] step %s SUCCEEDED", step.TaskName)
	}

	return details, nil
}

func (r *RollingRunner) runBackup(cfg RollingUpgradeConfig) error {
	r.logf("[rolling-upgrade] backing up etcd before upgrade")
	k := r.KobeFactory(cfg.Masters, nil)
	if r.BackupRunner != nil {
		return r.BackupRunner(k, r.Writer)
	}
	phase := backup.BackupClusterPhase{
		ClusterName: cfg.ClusterName,
		SSHConfig:   cfg.MasterSSH,
	}
	return phase.Run(k, r.Writer)
}

func (r *RollingRunner) runRollingEtcd(cfg RollingUpgradeConfig, step RollingStep) error {
	newEtcdVer := cfg.NewVars["etcd_version"]
	r.logf("[rolling-upgrade] upgrading etcd on %v to %s", step.Targets, newEtcdVer)
	k := r.KobeFactory(step.Targets, map[string]string{
		facts.EtcdVersionFactName: newEtcdVer,
		"upgrade_serial":          "1",
	})
	return phases.RunPlaybookAndGetResult(k, constant.PlaybookUpgradeRollingEtcd, "upgrade", r.Writer)
}

func (r *RollingRunner) runRollingMaster(
	ctx context.Context,
	cfg RollingUpgradeConfig,
	step RollingStep,
	targetKubeVer string,
	upgradeRuntime bool,
	nodeTimeout, nodeInterval time.Duration,
	clusterSnap *firstMasterCustomizations,
) error {
	nodeName := step.Targets[0]
	role := "master"
	if step.IsFirst {
		role = "first-master"
	}
	r.logf("[rolling-upgrade] upgrading control-plane node %s (%s) to %s", nodeName, role, targetKubeVer)

	// Refresh snapshot before each control-plane node if any customization was not yet captured
	// (e.g., on checkpoint resume), preserving custom kube-proxy nodeAffinity (such as KubeEdge
	// edge exclusion) and kube-system/kubelet-config serializeImagePulls: false across ALL
	// control-plane upgrades — kubeadm >= 1.30 can reconcile/overwrite kube-proxy affinity on
	// non-first master steps as well.
	var snap firstMasterCustomizations
	if clusterSnap != nil {
		snap = *clusterSnap
	}
	if r.KubeClient != nil && (snap.kubeProxyAffinity == nil || !snap.serializeImagePullsFalse) {
		fresh := snapshotFirstMasterCustomizations(ctx, r.KubeClient, r.logf)
		if snap.kubeProxyAffinity == nil && fresh.kubeProxyAffinity != nil {
			snap.kubeProxyAffinity = fresh.kubeProxyAffinity
		}
		if !snap.serializeImagePullsFalse && fresh.serializeImagePullsFalse {
			snap.serializeImagePullsFalse = true
		}
		if clusterSnap != nil {
			*clusterSnap = snap
		}
	}

	vars := buildNodeUpgradeVars(cfg, targetKubeVer, role, upgradeRuntime, 1)
	k := r.KobeFactory(step.Targets, vars)
	if err := phases.RunPlaybookAndGetResult(k, constant.PlaybookUpgradeRollingNode, "", r.Writer); err != nil {
		return err
	}

	if r.KubeClient != nil {
		r.logf("[rolling-upgrade] waiting for master node %s Ready and kubelet %s", nodeName, targetKubeVer)
		if err := clusterUtil.WaitNodeReadyAndVersion(ctx, r.KubeClient, nodeName, targetKubeVer, nodeTimeout, nodeInterval); err != nil {
			return fmt.Errorf("master node %s did not become Ready at %s: %w", nodeName, targetKubeVer, err)
		}
		ensureFailCgroupV1False := cfg.AllowCgroupV1 && isK8sMinorAtLeast(targetKubeVer, 35)
		restoreFirstMasterCustomizations(ctx, r.KubeClient, snap, ensureFailCgroupV1False, r.logf)
	}
	return nil
}

func (r *RollingRunner) runRollingWorkerBatch(
	ctx context.Context,
	cfg RollingUpgradeConfig,
	step RollingStep,
	targetKubeVer string,
	upgradeRuntime bool,
	nodeTimeout, nodeInterval time.Duration,
) error {
	r.logf("[rolling-upgrade] upgrading worker batch %v to %s", step.Targets, targetKubeVer)

	// Step 1: Cordon & Drain every node in this batch (tracking pre-existing cordons).
	preCordoned := make(map[string]bool, len(step.Targets))
	if r.KubeClient != nil {
		drainOpts := cfg.DrainOptions
		drainOpts.Logf = r.logf
		for _, nodeName := range step.Targets {
			prev, err := clusterUtil.CordonNodeForRolling(ctx, r.KubeClient, nodeName)
			if err != nil {
				return fmt.Errorf("cordon worker %s failed: %w", nodeName, err)
			}
			preCordoned[nodeName] = prev
			r.logf("[rolling-upgrade] cordoned worker %s (wasPreCordoned=%v)", nodeName, prev)

			if err := clusterUtil.DrainNode(ctx, r.KubeClient, nodeName, drainOpts); err != nil {
				return fmt.Errorf("drain worker %s failed: %w", nodeName, err)
			}
		}
	}

	// Step 2: Execute rolling node upgrade playbook scoped strictly to this batch.
	vars := buildNodeUpgradeVars(cfg, targetKubeVer, "worker", upgradeRuntime, len(step.Targets))
	k := r.KobeFactory(step.Targets, vars)
	if err := phases.RunPlaybookAndGetResult(k, constant.PlaybookUpgradeRollingNode, "", r.Writer); err != nil {
		return err
	}

	// Step 3: Verify each worker is Ready at target kubelet version, then Uncordon.
	if r.KubeClient != nil {
		for _, nodeName := range step.Targets {
			r.logf("[rolling-upgrade] waiting for worker %s Ready and kubelet %s", nodeName, targetKubeVer)
			if err := clusterUtil.WaitNodeReadyAndVersion(ctx, r.KubeClient, nodeName, targetKubeVer, nodeTimeout, nodeInterval); err != nil {
				return fmt.Errorf("worker node %s did not become Ready at %s: %w", nodeName, targetKubeVer, err)
			}
			if err := clusterUtil.UncordonNodeAfterRolling(ctx, r.KubeClient, nodeName, preCordoned[nodeName]); err != nil {
				return fmt.Errorf("uncordon worker %s failed: %w", nodeName, err)
			}
			if !preCordoned[nodeName] {
				r.logf("[rolling-upgrade] uncordoned worker %s", nodeName)
			}
		}
	}
	return nil
}

func (r *RollingRunner) runUpdateCertificates(cfg RollingUpgradeConfig, step RollingStep) error {
	r.logf("[rolling-upgrade] verifying/updating cluster certificates")
	k := r.KobeFactory(step.Targets, map[string]string{
		facts.KubeVersionFactName: versionUtil.StripSuffix(cfg.TargetVersion),
	})
	phase := prepare.CertificatesPhase{}
	return phase.Run(k, r.Writer)
}

func (r *RollingRunner) notify(details []model.TaskLogDetail) {
	if r.OnProgress != nil {
		cp := make([]model.TaskLogDetail, len(details))
		copy(cp, details)
		r.OnProgress(cp)
	}
}

func buildNodeUpgradeVars(cfg RollingUpgradeConfig, targetKubeVer, role string, upgradeRuntime bool, serial int) map[string]string {
	vars := map[string]string{
		facts.KubeUpgradeVersionFactName: targetKubeVer,
		"upgrade_node_role":              role,
		"upgrade_runtime":                strconv.FormatBool(upgradeRuntime),
		"upgrade_serial":                 strconv.Itoa(serial),
		"allow_cgroup_v1":                strconv.FormatBool(cfg.AllowCgroupV1),
	}
	if v := cfg.NewVars["docker_version"]; v != "" {
		vars[facts.DockerVersionFactName] = v
	}
	if v := cfg.NewVars["containerd_version"]; v != "" {
		vars[facts.ContainerdVersionFactName] = v
	}
	if v := cfg.NewVars["coredns_version"]; v != "" {
		vars[facts.CorednsVersionFactName] = v
	}
	if v := cfg.NewVars["calico_version"]; v != "" {
		vars[facts.CalicoVersionFactName] = v
	}
	return vars
}

type firstMasterCustomizations struct {
	kubeProxyAffinity        *corev1.Affinity
	serializeImagePullsFalse bool
}

func isK8sMinorAtLeast(ver string, minMinor int) bool {
	p, ok := versionUtil.Parse(ver)
	if !ok {
		return false
	}
	return p.Major > 1 || (p.Major == 1 && p.Minor >= minMinor)
}

func hasCustomAffinity(a *corev1.Affinity) bool {
	return a != nil && (a.NodeAffinity != nil || a.PodAffinity != nil || a.PodAntiAffinity != nil)
}

func snapshotFirstMasterCustomizations(ctx context.Context, client kubernetes.Interface, logf func(string, ...interface{})) firstMasterCustomizations {
	var snap firstMasterCustomizations
	snapCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	if ds, err := client.AppsV1().DaemonSets("kube-system").Get(snapCtx, "kube-proxy", metav1.GetOptions{}); err == nil && ds != nil {
		if hasCustomAffinity(ds.Spec.Template.Spec.Affinity) {
			snap.kubeProxyAffinity = ds.Spec.Template.Spec.Affinity.DeepCopy()
			logf("[rolling-upgrade] snapshotted custom kube-system/kube-proxy DaemonSet affinity before control-plane upgrade")
		}
	}

	if cm, err := client.CoreV1().ConfigMaps("kube-system").Get(snapCtx, "kubelet-config", metav1.GetOptions{}); err == nil && cm != nil {
		if kubeletCfg := cm.Data["kubelet"]; hasYAMLBoolKey(kubeletCfg, "serializeImagePulls", false) {
			snap.serializeImagePullsFalse = true
			logf("[rolling-upgrade] snapshotted serializeImagePulls=false from kube-system/kubelet-config ConfigMap")
		}
	}
	return snap
}

func restoreFirstMasterCustomizations(
	ctx context.Context,
	client kubernetes.Interface,
	snap firstMasterCustomizations,
	ensureFailCgroupV1False bool,
	logf func(string, ...interface{}),
) {
	restoreCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	if snap.kubeProxyAffinity != nil {
		var lastErr error
		for attempt := 0; attempt < 3; attempt++ {
			ds, err := client.AppsV1().DaemonSets("kube-system").Get(restoreCtx, "kube-proxy", metav1.GetOptions{})
			if err != nil {
				lastErr = fmt.Errorf("fetch kube-system/kube-proxy: %w", err)
				break
			}
			if reflect.DeepEqual(ds.Spec.Template.Spec.Affinity, snap.kubeProxyAffinity) {
				lastErr = nil
				break
			}
			dsCopy := ds.DeepCopy()
			dsCopy.Spec.Template.Spec.Affinity = snap.kubeProxyAffinity.DeepCopy()
			if _, err := client.AppsV1().DaemonSets("kube-system").Update(restoreCtx, dsCopy, metav1.UpdateOptions{}); err != nil {
				lastErr = err
				continue
			}
			lastErr = nil
			logf("[rolling-upgrade] restored custom kube-system/kube-proxy DaemonSet affinity after control-plane upgrade")
			break
		}
		if lastErr != nil {
			logf("[rolling-upgrade] warning: failed to restore kube-system/kube-proxy affinity: %v", lastErr)
		}
	}

	if snap.serializeImagePullsFalse || ensureFailCgroupV1False {
		cm, err := client.CoreV1().ConfigMaps("kube-system").Get(restoreCtx, "kubelet-config", metav1.GetOptions{})
		if err != nil {
			logf("[rolling-upgrade] warning: unable to fetch kube-system/kubelet-config ConfigMap: %v", err)
			return
		}
		kubeletCfg, ok := cm.Data["kubelet"]
		if !ok {
			return
		}
		updated := kubeletCfg
		if snap.serializeImagePullsFalse {
			updated = upsertYAMLBoolKey(updated, "serializeImagePulls", false)
		}
		if ensureFailCgroupV1False {
			updated = upsertYAMLBoolKey(updated, "failCgroupV1", false)
		}
		if updated != kubeletCfg {
			cmCopy := cm.DeepCopy()
			if cmCopy.Data == nil {
				cmCopy.Data = map[string]string{}
			}
			cmCopy.Data["kubelet"] = updated
			if _, err := client.CoreV1().ConfigMaps("kube-system").Update(restoreCtx, cmCopy, metav1.UpdateOptions{}); err != nil {
				logf("[rolling-upgrade] warning: failed to restore kube-system/kubelet-config customizations: %v", err)
			} else {
				logf("[rolling-upgrade] restored kube-system/kubelet-config customizations (serializeImagePulls=%v, failCgroupV1=%v)", !snap.serializeImagePullsFalse, !ensureFailCgroupV1False)
			}
		}
	}
}

func hasYAMLBoolKey(doc, key string, val bool) bool {
	want := fmt.Sprintf("%s: %t", key, val)
	for _, line := range strings.Split(doc, "\n") {
		if strings.TrimSpace(line) == want {
			return true
		}
	}
	return false
}

func upsertYAMLBoolKey(doc, key string, val bool) string {
	targetLine := fmt.Sprintf("%s: %t", key, val)
	lines := strings.Split(doc, "\n")
	prefix := key + ":"
	replaced := false
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), prefix) {
			indentLen := len(line) - len(strings.TrimLeft(line, " \t"))
			lines[i] = line[:indentLen] + targetLine
			replaced = true
		}
	}
	if replaced {
		return strings.Join(lines, "\n")
	}
	trimmed := strings.TrimRight(doc, "\n")
	if trimmed == "" {
		return targetLine + "\n"
	}
	return trimmed + "\n" + targetLine + "\n"
}

func isRuntimeUpgradeNeeded(runtimeType string, oldVars, newVars map[string]string) bool {
	key := ""
	switch runtimeType {
	case "docker":
		key = "docker_version"
	case "containerd":
		key = "containerd_version"
	default:
		return false
	}
	return versionUtil.IsNewerThan(newVars[key], oldVars[key])
}

// NewTargetKobeFactory creates a standard kobe factory that parses the cluster inventory
// ONCE (avoiding redundant per-step `ansible -m setup` SSH probes across every node) and
// clones only the groups/vars for each step's target hostnames in "upgrade-target".
func NewTargetKobeFactory(cluster model.Cluster) TargetKobeFactory {
	ntpServerRepo := repository.NewNtpServerRepository()
	ntps, _ := ntpServerRepo.GetAddressStr()
	manifest, _ := GetManiFestBy(cluster.Version)
	manifestVars := manifest.GetVars()
	clusterVars := cluster.GetKobeVars()
	baseInv := cluster.ParseInventory()

	return func(targets []string, extraVars map[string]string) kobe.Interface {
		inv := cloneInventoryWithTargets(baseInv, targets)
		k := kobe.NewAnsible(&kobe.Config{Inventory: inv})
		for key, val := range facts.DefaultFacts {
			k.SetVar(key, val)
		}
		for key, val := range clusterVars {
			k.SetVar(key, val)
		}
		k.SetVar(facts.ClusterNameFactName, cluster.Name)
		k.SetVar(facts.NtpServerFactName, ntps)
		for key, val := range manifestVars {
			k.SetVar(key, val)
		}
		for key, val := range extraVars {
			k.SetVar(key, val)
		}
		return k
	}
}

func cloneInventoryWithTargets(base *api.Inventory, targets []string) *api.Inventory {
	if base == nil {
		return &api.Inventory{}
	}
	groups := make([]*api.Group, 0, len(base.Groups)+1)
	foundTarget := false
	for _, g := range base.Groups {
		cp := &api.Group{
			Name:     g.Name,
			Hosts:    append([]string(nil), g.Hosts...),
			Children: append([]string(nil), g.Children...),
			Vars:     make(map[string]string, len(g.Vars)),
		}
		for k, v := range g.Vars {
			cp.Vars[k] = v
		}
		if cp.Name == "upgrade-target" {
			cp.Hosts = append([]string(nil), targets...)
			foundTarget = true
		}
		groups = append(groups, cp)
	}
	if !foundTarget {
		groups = append(groups, &api.Group{
			Name:     "upgrade-target",
			Hosts:    append([]string(nil), targets...),
			Children: []string{},
			Vars:     map[string]string{},
		})
	}
	varsCopy := make(map[string]string, len(base.Vars))
	for k, v := range base.Vars {
		varsCopy[k] = v
	}
	return &api.Inventory{
		Hosts:  base.Hosts,
		Groups: groups,
		Vars:   varsCopy,
	}
}

// ExtractClusterRoles splits running cluster nodes into ordered master and worker-only slices.
func ExtractClusterRoles(cluster model.Cluster) (masters []string, workers []string) {
	masterSet := make(map[string]struct{})
	for _, node := range cluster.Nodes {
		if node.Status != "" && node.Status != constant.StatusRunning {
			continue
		}
		if node.Role == constant.NodeRoleNameMaster {
			masters = append(masters, node.Name)
			masterSet[node.Name] = struct{}{}
		}
	}
	for _, node := range cluster.Nodes {
		if node.Status != "" && node.Status != constant.StatusRunning {
			continue
		}
		if node.Role == constant.NodeRoleNameWorker {
			if _, isMaster := masterSet[node.Name]; !isMaster {
				workers = append(workers, node.Name)
			}
		}
	}
	return masters, workers
}

// BuildDrainOptionsFromUpgrade constructs DrainOptions from dto.ClusterUpgrade.
func BuildDrainOptionsFromUpgrade(req dto.ClusterUpgrade) clusterUtil.DrainOptions {
	return clusterUtil.DrainOptions{
		Timeout:            time.Duration(req.NormalizedDrainTimeoutSeconds()) * time.Second,
		IgnoreDaemonSets:   req.ShouldIgnoreDaemonSets(),
		DeleteEmptyDirData: req.ShouldDeleteEmptyDirData(),
		Force:              req.ForceDrain,
	}
}

func reconcileDetails(existing []model.TaskLogDetail, steps []RollingStep) []model.TaskLogDetail {
	byName := make(map[string]model.TaskLogDetail, len(existing))
	for _, d := range existing {
		prev, exists := byName[d.Task]
		if !exists || d.Status == constant.TaskLogStatusSuccess || (prev.Status != constant.TaskLogStatusSuccess && d.LastProbeTime >= prev.LastProbeTime) {
			byName[d.Task] = d
		}
	}
	out := make([]model.TaskLogDetail, 0, len(steps))
	for _, s := range steps {
		if d, ok := byName[s.TaskName]; ok {
			out = append(out, d)
		} else {
			out = append(out, model.TaskLogDetail{
				ID:     uuid.NewV4().String(),
				Task:   s.TaskName,
				Status: constant.StatusWaiting,
			})
		}
	}
	return out
}

func findDetailIndex(details []model.TaskLogDetail, taskName string) int {
	for i := range details {
		if details[i].Task == taskName {
			return i
		}
	}
	return -1
}

func markDetailRunning(details []model.TaskLogDetail, idx int) {
	if idx < 0 || idx >= len(details) {
		return
	}
	now := time.Now().Unix()
	details[idx].Status = constant.TaskLogStatusRunning
	details[idx].Message = ""
	details[idx].StartTime = now
	details[idx].LastProbeTime = now
	details[idx].EndTime = 0
}

func markDetailSuccess(details []model.TaskLogDetail, idx int) {
	if idx < 0 || idx >= len(details) {
		return
	}
	now := time.Now().Unix()
	details[idx].Status = constant.TaskLogStatusSuccess
	details[idx].Message = ""
	details[idx].LastProbeTime = now
	details[idx].EndTime = now
}

func markDetailFailed(details []model.TaskLogDetail, idx int, msg string) {
	if idx < 0 || idx >= len(details) {
		return
	}
	now := time.Now().Unix()
	details[idx].Status = constant.TaskLogStatusFailed
	details[idx].Message = msg
	details[idx].LastProbeTime = now
	details[idx].EndTime = now
}
