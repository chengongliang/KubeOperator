package service

import (
	"context"
	"crypto/tls"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/KubeOperator/KubeOperator/pkg/constant"
	"github.com/KubeOperator/KubeOperator/pkg/dto"
	"github.com/KubeOperator/KubeOperator/pkg/model"
	"github.com/KubeOperator/KubeOperator/pkg/service/cluster/adm"
	clusterUtil "github.com/KubeOperator/KubeOperator/pkg/util/cluster"
	versionUtil "github.com/KubeOperator/KubeOperator/pkg/util/version"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// ValidateUpgradeVersionAndRuntime performs deterministic version-skew, runtime compatibility,
// and cross-version breaking-change milestone checks across K8s 1.21 through 1.38+.
func ValidateUpgradeVersionAndRuntime(currentVersion, targetVersion, runtimeType string) (items []dto.ClusterUpgradePreflightItem, needRuntimeMigrate bool) {
	if targetVersion == "" {
		return []dto.ClusterUpgradePreflightItem{
			{Name: "version_skew", Level: dto.PreflightLevelError, Message: "target version is required"},
		}, false
	}

	diff, err := versionUtil.MinorDiff(currentVersion, targetVersion)
	if err != nil {
		return []dto.ClusterUpgradePreflightItem{
			{Name: "version_skew", Level: dto.PreflightLevelError, Message: err.Error()},
		}, false
	}

	switch {
	case diff < 0:
		items = append(items, dto.ClusterUpgradePreflightItem{
			Name:    "version_skew",
			Level:   dto.PreflightLevelError,
			Message: fmt.Sprintf("downgrade from %s to %s is not supported", currentVersion, targetVersion),
		})
	case diff == 0:
		if !versionUtil.IsNewerThan(targetVersion, currentVersion) {
			items = append(items, dto.ClusterUpgradePreflightItem{
				Name:    "version_skew",
				Level:   dto.PreflightLevelError,
				Message: fmt.Sprintf("target version %s must be newer than current version %s", targetVersion, currentVersion),
			})
		} else {
			items = append(items, dto.ClusterUpgradePreflightItem{
				Name:    "version_skew",
				Level:   dto.PreflightLevelPass,
				Message: fmt.Sprintf("patch upgrade %s -> %s is valid", currentVersion, targetVersion),
			})
		}
	case diff == 1:
		items = append(items, dto.ClusterUpgradePreflightItem{
			Name:    "version_skew",
			Level:   dto.PreflightLevelPass,
			Message: fmt.Sprintf("adjacent minor upgrade %s -> %s is valid", currentVersion, targetVersion),
		})
	default:
		items = append(items, dto.ClusterUpgradePreflightItem{
			Name:    "version_skew",
			Level:   dto.PreflightLevelError,
			Message: fmt.Sprintf("skipping minor versions (%s -> %s, minor diff=%d) is forbidden by Kubernetes; upgrade one minor version at a time", currentVersion, targetVersion, diff),
		})
	}

	// K8s 1.24+ removed dockershim.
	targetParsed, ok := versionUtil.Parse(targetVersion)
	currentParsed, curOk := versionUtil.Parse(currentVersion)
	if ok && (targetParsed.Major > 1 || (targetParsed.Major == 1 && targetParsed.Minor >= 24)) {
		if strings.EqualFold(runtimeType, "docker") {
			needRuntimeMigrate = true
			items = append(items, dto.ClusterUpgradePreflightItem{
				Name:    "runtime_compatibility",
				Level:   dto.PreflightLevelError,
				Message: fmt.Sprintf("Kubernetes %s removed dockershim; please run rolling Docker -> containerd migration before upgrading to >= v1.24", targetVersion),
			})
		} else {
			items = append(items, dto.ClusterUpgradePreflightItem{
				Name:    "runtime_compatibility",
				Level:   dto.PreflightLevelPass,
				Message: fmt.Sprintf("container runtime %q is compatible with %s", runtimeType, targetVersion),
			})
		}
	} else {
		items = append(items, dto.ClusterUpgradePreflightItem{
			Name:    "runtime_compatibility",
			Level:   dto.PreflightLevelPass,
			Message: fmt.Sprintf("container runtime %q is compatible with %s", runtimeType, targetVersion),
		})
	}

	// Highlight key K8s breaking-change milestones as advisory warnings.
	if ok && curOk && currentParsed.Major == 1 && targetParsed.Major == 1 {
		if currentParsed.Minor < 25 && targetParsed.Minor >= 25 {
			items = append(items, dto.ClusterUpgradePreflightItem{
				Name:    "k8s_125_breaking_changes",
				Level:   dto.PreflightLevelWarn,
				Message: "Kubernetes 1.25 removes PodSecurityPolicy and policy/v1beta1/batch/v1beta1 APIs; kubeadm-config will be migrated to v1beta3 automatically",
			})
		}
		if currentParsed.Minor < 27 && targetParsed.Minor >= 27 {
			items = append(items, dto.ClusterUpgradePreflightItem{
				Name:    "k8s_127_kubelet_flags",
				Level:   dto.PreflightLevelWarn,
				Message: "Kubernetes 1.27 removes --container-runtime=remote, --pod-eviction-timeout, and --apiserver-count; rolling upgrade playbook cleans legacy flags automatically",
			})
		}
		if currentParsed.Minor < 29 && targetParsed.Minor >= 29 {
			items = append(items, dto.ClusterUpgradePreflightItem{
				Name:    "k8s_129_breaking_changes",
				Level:   dto.PreflightLevelWarn,
				Message: "Kubernetes 1.29 removes flowcontrol.apiserver.k8s.io/v1beta2 and KubeProxyConfiguration.udpIdleTimeout (cleaned automatically during upgrade)",
			})
		}
		if currentParsed.Minor < 30 && targetParsed.Minor >= 30 {
			items = append(items, dto.ClusterUpgradePreflightItem{
				Name:    "k8s_130_kubeadm_upgrade_config",
				Level:   dto.PreflightLevelWarn,
				Message: "Kubernetes 1.30 removes SecurityContextDeny admission plugin and switches kubeadm upgrade apply to in-cluster kubeadm-config ConfigMap",
			})
		}
		if currentParsed.Minor < 31 && targetParsed.Minor >= 31 {
			items = append(items, dto.ClusterUpgradePreflightItem{
				Name:    "k8s_131_v1beta4_migration",
				Level:   dto.PreflightLevelWarn,
				Message: "Kubernetes 1.31 migrates kubeadm config to kubeadm.k8s.io/v1beta4, removes in-tree cloud/volume plugins and --keep-terminated-pod-volumes, and updates pause to 3.10",
			})
		}
		if currentParsed.Minor < 32 && targetParsed.Minor >= 32 {
			items = append(items, dto.ClusterUpgradePreflightItem{
				Name:    "k8s_132_containerd_v2",
				Level:   dto.PreflightLevelWarn,
				Message: "Kubernetes 1.32 removes flowcontrol.apiserver.k8s.io/v1beta3, purges legacy GA feature gates, and upgrades containerd to 2.0 (config.toml v3 + /etc/containerd/certs.d)",
			})
		}
		if currentParsed.Minor < 34 && targetParsed.Minor >= 34 {
			items = append(items, dto.ClusterUpgradePreflightItem{
				Name:    "k8s_134_etcd_36",
				Level:   dto.PreflightLevelWarn,
				Message: "Kubernetes 1.34 upgrades etcd from 3.5 to 3.6 (v2store removed, requires prior etcd >= v3.5.24 and etcdutl) and updates pause to 3.10.1",
			})
		}
		if currentParsed.Minor < 35 && targetParsed.Minor >= 35 {
			items = append(items, dto.ClusterUpgradePreflightItem{
				Name:    "k8s_135_cgroup_v2",
				Level:   dto.PreflightLevelWarn,
				Message: "Kubernetes 1.35 deprecates cgroup v1 with failCgroupV1=true by default and upgrades containerd to 2.3 LTS; nodes must use cgroup v2 (kernel >= 5.8) or explicitly opt into allowCgroupV1",
			})
		}
		if currentParsed.Minor < 36 && targetParsed.Minor >= 36 {
			items = append(items, dto.ClusterUpgradePreflightItem{
				Name:    "k8s_136_pause_and_auth",
				Level:   dto.PreflightLevelWarn,
				Message: "Kubernetes 1.36 updates pause to 3.10.2, graduates User Namespaces in Pods to GA, and enables fine-grained Kubelet API authorization",
			})
		}
		if currentParsed.Minor < 37 && targetParsed.Minor >= 37 {
			items = append(items, dto.ClusterUpgradePreflightItem{
				Name:    "k8s_137_v1beta3_removed",
				Level:   dto.PreflightLevelWarn,
				Message: "Kubernetes 1.37 removes kubeadm.k8s.io/v1beta3 (v1beta4 required) and upgrades etcd from 3.6 to 3.7",
			})
		}
		if currentParsed.Minor < 38 && targetParsed.Minor >= 38 {
			items = append(items, dto.ClusterUpgradePreflightItem{
				Name:    "k8s_138_latest_release",
				Level:   dto.PreflightLevelWarn,
				Message: "Kubernetes 1.38 (latest stable) brings Pod-level resources GA, etcd v3.7.3, and containerd 2.4",
			})
		}
	}

	return items, needRuntimeMigrate
}

// ValidateEtcdUpgradePath enforces etcd's upgrade prerequisites:
// - No skipping minor versions (e.g. 3.5 -> 3.7 directly is forbidden)
// - Upgrading 3.5 -> 3.6 requires being on at least v3.5.24 (recommended v3.5.32+/v3.5.37) first.
func ValidateEtcdUpgradePath(oldEtcd, newEtcd string) *dto.ClusterUpgradePreflightItem {
	if oldEtcd == "" || newEtcd == "" || !versionUtil.IsNewerThan(newEtcd, oldEtcd) {
		return nil
	}
	oldP, ok1 := versionUtil.Parse(oldEtcd)
	newP, ok2 := versionUtil.Parse(newEtcd)
	if !ok1 || !ok2 {
		return nil
	}
	if oldP.Major == newP.Major && newP.Minor-oldP.Minor > 1 {
		return &dto.ClusterUpgradePreflightItem{
			Name:    "etcd_upgrade_path",
			Level:   dto.PreflightLevelError,
			Message: fmt.Sprintf("etcd cannot skip minor versions (%s -> %s); upgrade one etcd minor release at a time", oldEtcd, newEtcd),
		}
	}
	if oldP.Major == 3 && oldP.Minor == 5 && newP.Major == 3 && newP.Minor == 6 && oldP.Patch < 24 {
		return &dto.ClusterUpgradePreflightItem{
			Name:    "etcd_upgrade_path",
			Level:   dto.PreflightLevelError,
			Message: fmt.Sprintf("upgrading etcd from %s to %s requires stepping through etcd >= v3.5.24 (recommended v3.5.37) first to avoid member sync bugs", oldEtcd, newEtcd),
		}
	}
	return &dto.ClusterUpgradePreflightItem{
		Name:    "etcd_upgrade_path",
		Level:   dto.PreflightLevelPass,
		Message: fmt.Sprintf("etcd rolling upgrade path %s -> %s is valid", oldEtcd, newEtcd),
	}
}

// ValidateNodeSystemCompatibility checks Kubernetes node readiness, disk/memory/PID pressure,
// and Linux kernel/cgroup v2 compatibility for K8s >= 1.35. Edge nodes (KubeEdge) are excluded
// from cloud-node kernel compatibility gating.
func ValidateNodeSystemCompatibility(nodes []corev1.Node, targetVersion string, allowCgroupV1 bool) (items []dto.ClusterUpgradePreflightItem, needCgroupV2 bool) {
	var notReady []string
	var pressured []string
	var legacyKernelNodes []string
	var olderCgroupV2KernelNodes []string

	targetParsed, targetOk := versionUtil.Parse(targetVersion)
	checkCgroupV2 := targetOk && (targetParsed.Major > 1 || (targetParsed.Major == 1 && targetParsed.Minor >= 35))

	for _, n := range nodes {
		if !clusterUtil.IsNodeReady(n) {
			notReady = append(notReady, n.Name)
		}
		if isEdgeNode(n) {
			continue
		}
		for _, cond := range n.Status.Conditions {
			if (cond.Type == corev1.NodeDiskPressure || cond.Type == corev1.NodeMemoryPressure || cond.Type == corev1.NodePIDPressure) && cond.Status == corev1.ConditionTrue {
				pressured = append(pressured, fmt.Sprintf("%s(%s)", n.Name, cond.Type))
			}
		}
		if checkCgroupV2 && n.Status.NodeInfo.KernelVersion != "" {
			if kp, ok := parseKernelMajorMinor(n.Status.NodeInfo.KernelVersion); ok {
				// Kernel < 4.15 (e.g. CentOS 7 3.10) lacks required cgroup v2 controllers (devices/memory/pids).
				if kp.Major < 4 || (kp.Major == 4 && kp.Minor < 15) {
					legacyKernelNodes = append(legacyKernelNodes, fmt.Sprintf("%s(%s)", n.Name, n.Status.NodeInfo.KernelVersion))
				} else if kp.Major < 5 || (kp.Major == 5 && kp.Minor < 8) {
					olderCgroupV2KernelNodes = append(olderCgroupV2KernelNodes, fmt.Sprintf("%s(%s)", n.Name, n.Status.NodeInfo.KernelVersion))
				}
			}
		}
	}

	if len(notReady) > 0 {
		items = append(items, dto.ClusterUpgradePreflightItem{
			Name:    "cluster_nodes_ready",
			Level:   dto.PreflightLevelError,
			Message: fmt.Sprintf("%d node(s) are NotReady: %s", len(notReady), strings.Join(notReady, ", ")),
		})
	} else {
		items = append(items, dto.ClusterUpgradePreflightItem{
			Name:    "cluster_nodes_ready",
			Level:   dto.PreflightLevelPass,
			Message: fmt.Sprintf("all %d Kubernetes nodes are Ready", len(nodes)),
		})
	}

	if len(pressured) > 0 {
		items = append(items, dto.ClusterUpgradePreflightItem{
			Name:    "node_resource_pressure",
			Level:   dto.PreflightLevelWarn,
			Message: fmt.Sprintf("node pressure detected on %s; resolve DiskPressure/MemoryPressure before upgrade to prevent kubelet ImageGC evicting loaded images", strings.Join(pressured, ", ")),
		})
	}

	if checkCgroupV2 {
		if len(legacyKernelNodes) > 0 {
			needCgroupV2 = true
			if allowCgroupV1 {
				items = append(items, dto.ClusterUpgradePreflightItem{
					Name:    "cgroup_v2_compatibility",
					Level:   dto.PreflightLevelWarn,
					Message: fmt.Sprintf("legacy cgroup v1 kernel detected on %s for %s; allowCgroupV1=true will apply failCgroupV1=false and skip SystemVerification (migrate OS to kernel >= 5.8 / cgroup v2 ASAP)", strings.Join(legacyKernelNodes, ", "), targetVersion),
				})
			} else {
				items = append(items, dto.ClusterUpgradePreflightItem{
					Name:    "cgroup_v2_compatibility",
					Level:   dto.PreflightLevelError,
					Message: fmt.Sprintf("Kubernetes %s enables failCgroupV1=true by default, but legacy cgroup v1 kernel was detected on %s; upgrade node OS to cgroup v2 (kernel >= 5.8) or explicitly enable allowCgroupV1 override", targetVersion, strings.Join(legacyKernelNodes, ", ")),
				})
			}
		} else if len(olderCgroupV2KernelNodes) > 0 {
			items = append(items, dto.ClusterUpgradePreflightItem{
				Name:    "cgroup_v2_compatibility",
				Level:   dto.PreflightLevelWarn,
				Message: fmt.Sprintf("kernel < 5.8 detected on %s; confirm cgroup v2 unified hierarchy (/sys/fs/cgroup/cgroup.controllers) is enabled before upgrading to %s", strings.Join(olderCgroupV2KernelNodes, ", "), targetVersion),
			})
		} else {
			items = append(items, dto.ClusterUpgradePreflightItem{
				Name:    "cgroup_v2_compatibility",
				Level:   dto.PreflightLevelPass,
				Message: fmt.Sprintf("all cloud node kernels meet cgroup v2 baseline for %s", targetVersion),
			})
		}
	}

	return items, needCgroupV2
}

func isEdgeNode(node corev1.Node) bool {
	if node.Labels == nil {
		return false
	}
	if _, ok := node.Labels["node-role.kubernetes.io/edge"]; ok {
		return true
	}
	if _, ok := node.Labels["node-role.kubernetes.io/agent"]; ok {
		return true
	}
	return false
}

func parseKernelMajorMinor(kernel string) (versionUtil.Parsed, bool) {
	s := strings.TrimSpace(kernel)
	if idx := strings.IndexAny(s, "-+"); idx >= 0 {
		s = s[:idx]
	}
	return versionUtil.Parse(s)
}

// CheckBlockingPDBs scans cluster PodDisruptionBudgets and warns if any active PDB currently
// reports DisruptionsAllowed == 0, which will block worker node draining during rolling upgrade.
func CheckBlockingPDBs(ctx context.Context, client kubernetes.Interface) dto.ClusterUpgradePreflightItem {
	pdbList, err := client.PolicyV1().PodDisruptionBudgets(metav1.NamespaceAll).List(ctx, metav1.ListOptions{})
	if err != nil {
		return dto.ClusterUpgradePreflightItem{
			Name:    "blocking_pdbs",
			Level:   dto.PreflightLevelWarn,
			Message: fmt.Sprintf("could not inspect policy/v1 PodDisruptionBudgets: %v", err),
		}
	}
	var blocking []string
	for _, pdb := range pdbList.Items {
		if pdb.Status.ExpectedPods > 0 && pdb.Status.DisruptionsAllowed == 0 {
			blocking = append(blocking, fmt.Sprintf("%s/%s", pdb.Namespace, pdb.Name))
		}
	}
	sort.Strings(blocking)
	if len(blocking) > 0 {
		shown := blocking
		suffix := ""
		if len(shown) > 8 {
			shown = shown[:8]
			suffix = fmt.Sprintf(" (+%d more)", len(blocking)-8)
		}
		return dto.ClusterUpgradePreflightItem{
			Name:    "blocking_pdbs",
			Level:   dto.PreflightLevelWarn,
			Message: fmt.Sprintf("%d PodDisruptionBudget(s) currently allow 0 disruptions and may block worker drain: %s%s", len(blocking), strings.Join(shown, ", "), suffix),
		}
	}
	return dto.ClusterUpgradePreflightItem{
		Name:    "blocking_pdbs",
		Level:   dto.PreflightLevelPass,
		Message: fmt.Sprintf("no zero-disruption PodDisruptionBudgets found (%d checked)", len(pdbList.Items)),
	}
}

// MinorVersionMilestones returns concise upgrade-relevant milestone tags for a K8s 1.x minor version.
func MinorVersionMilestones(minor int) []string {
	switch minor {
	case 24:
		return []string{"dockershim removed (containerd required)"}
	case 25:
		return []string{"PSP removed", "registry.k8s.io", "kubeadm v1beta3"}
	case 26:
		return []string{"CRI v1", "pause 3.9"}
	case 27:
		return []string{"legacy kubelet/apiserver flags removed", "containerd 1.7"}
	case 29:
		return []string{"flowcontrol/v1beta2 removed", "kube-proxy udpIdleTimeout removed"}
	case 30:
		return []string{"kubeadm UpgradeConfiguration", "SecurityContextDeny removed"}
	case 31:
		return []string{"kubeadm v1beta4", "pause 3.10", "in-tree cloud/volume removed"}
	case 32:
		return []string{"containerd 2.0 (config v3 + certs.d)", "flowcontrol/v1beta3 removed"}
	case 33:
		return []string{"etcd v3.5.37 bridge (>= 3.5.32 before 3.6)"}
	case 34:
		return []string{"etcd 3.6 (v2store removed, etcdutl)", "pause 3.10.1"}
	case 35:
		return []string{"cgroup v2 default (failCgroupV1=true)", "containerd 2.3 LTS"}
	case 36:
		return []string{"pause 3.10.2", "User Namespaces GA"}
	case 37:
		return []string{"kubeadm v1beta3 removed", "etcd 3.7"}
	case 38:
		return []string{"latest stable (v1.38.0)", "containerd 2.4", "Pod-level resources GA"}
	default:
		return nil
	}
}

// BuildUpgradeRoadmap computes the ordered sequential minor upgrade roadmap from currentVersion
// to the latest available manifest in manifests, picking the highest patch/ko release per minor.
func BuildUpgradeRoadmap(currentVersion string, manifests []dto.ClusterManifest) ([]dto.UpgradeRoadmapStep, string) {
	curP, ok := versionUtil.Parse(currentVersion)
	if !ok || len(manifests) == 0 {
		return nil, ""
	}

	bestByMinor := make(map[int]dto.ClusterManifest)
	var currentManifest *dto.ClusterManifest
	latestVer := ""

	for i := range manifests {
		m := manifests[i]
		name := m.Name
		if name == "" {
			name = m.Version
		}
		p, pok := versionUtil.Parse(name)
		if !pok || p.Major != curP.Major {
			continue
		}
		if latestVer == "" || versionUtil.IsNewerThan(name, latestVer) {
			latestVer = name
		}
		if name == currentVersion {
			cm := m
			currentManifest = &cm
		}
		if p.Minor < curP.Minor {
			continue
		}
		if p.Minor == curP.Minor && !versionUtil.IsNewerThan(name, currentVersion) {
			continue
		}
		prev, exists := bestByMinor[p.Minor]
		if !exists || versionUtil.IsNewerThan(name, prev.Name) {
			bestByMinor[p.Minor] = m
		}
	}

	var minors []int
	for minor := range bestByMinor {
		minors = append(minors, minor)
	}
	sort.Ints(minors)

	var steps []dto.UpgradeRoadmapStep
	curStep := dto.UpgradeRoadmapStep{
		Version:   currentVersion,
		IsActive:  true,
		IsCurrent: true,
	}
	if currentManifest != nil {
		vars := currentManifest.GetVars()
		curStep.IsActive = currentManifest.IsActive
		curStep.EtcdVersion = vars["etcd_version"]
		curStep.ContainerdVersion = vars["containerd_version"]
		curStep.CoreDNSVersion = vars["coredns_version"]
	}
	steps = append(steps, curStep)

	for _, minor := range minors {
		m := bestByMinor[minor]
		vars := m.GetVars()
		isNext := (minor == curP.Minor && versionUtil.IsNewerThan(m.Name, currentVersion)) || minor == curP.Minor+1
		steps = append(steps, dto.UpgradeRoadmapStep{
			Version:           m.Name,
			IsActive:          m.IsActive,
			IsNext:            isNext,
			EtcdVersion:       vars["etcd_version"],
			ContainerdVersion: vars["containerd_version"],
			CoreDNSVersion:    vars["coredns_version"],
			Milestones:        MinorVersionMilestones(minor),
		})
	}
	return steps, latestVer
}

// ExpectedOfflineBundlePaths returns the relative oss-proxy paths required for upgrading
// from oldVars to newVars at targetVersion on the given architecture.
func ExpectedOfflineBundlePaths(oldVars, newVars map[string]string, runtimeType, targetVersion, arch string) []string {
	kubeVer := versionUtil.StripSuffix(targetVersion)
	if kubeVer == "" {
		return nil
	}
	if arch == "" {
		arch = "amd64"
	}
	paths := []string{
		fmt.Sprintf("k8s/%s/%s/k8s.tar.gz", kubeVer, arch),
		fmt.Sprintf("k8s/%s/%s/pause.tar", kubeVer, arch),
	}
	if newEtcd := newVars["etcd_version"]; newEtcd != "" && versionUtil.IsNewerThan(newEtcd, oldVars["etcd_version"]) {
		paths = append(paths, fmt.Sprintf("etcd/%s/%s/etcd-%s-linux-%s.tar.gz", newEtcd, arch, newEtcd, arch))
	}
	if strings.EqualFold(runtimeType, "containerd") {
		if newCtrd := newVars["containerd_version"]; newCtrd != "" && versionUtil.IsNewerThan(newCtrd, oldVars["containerd_version"]) {
			paths = append(paths, fmt.Sprintf("containerd/%s/%s/containerd-%s-linux-%s.tar.gz", newCtrd, arch, newCtrd, arch))
		}
	}
	return paths
}

func (c *clusterUpgradeService) Preflight(req dto.ClusterUpgrade) (*dto.ClusterUpgradePreflightResult, error) {
	cluster, err := c.clusterRepo.GetWithPreload(req.ClusterName, []string{
		"SpecConf", "SpecNetwork", "SpecRuntime", "Secret",
		"Nodes", "Nodes.Host", "Nodes.Host.Credential",
	})
	if err != nil {
		return nil, fmt.Errorf("can not get cluster %s error %s", req.ClusterName, err.Error())
	}

	res := &dto.ClusterUpgradePreflightResult{
		ClusterName:    cluster.Name,
		CurrentVersion: cluster.Version,
		TargetVersion:  req.Version,
		RuntimeType:    cluster.SpecRuntime.RuntimeType,
		CanUpgrade:     true,
	}

	// Build sequential roadmap to latest available manifest (best-effort).
	if allManifests, mErr := NewClusterManifestService().List(); mErr == nil {
		roadmap, latest := BuildUpgradeRoadmap(cluster.Version, allManifests)
		res.UpgradeRoadmap = roadmap
		res.LatestVersion = latest
	}

	// 1. Cluster source & status check
	if cluster.Source == constant.ClusterSourceExternal {
		res.Items = append(res.Items, dto.ClusterUpgradePreflightItem{
			Name:    "cluster_source",
			Level:   dto.PreflightLevelError,
			Message: "external imported clusters cannot be upgraded via KubeOperator",
		})
	} else if cluster.Status != constant.StatusRunning && cluster.Status != constant.StatusFailed {
		res.Items = append(res.Items, dto.ClusterUpgradePreflightItem{
			Name:    "cluster_status",
			Level:   dto.PreflightLevelError,
			Message: fmt.Sprintf("cluster status %q does not allow upgrade (must be Running or Failed)", cluster.Status),
		})
	} else {
		res.Items = append(res.Items, dto.ClusterUpgradePreflightItem{
			Name:    "cluster_status",
			Level:   dto.PreflightLevelPass,
			Message: fmt.Sprintf("cluster status is %s", cluster.Status),
		})
	}

	// 2. Version skew & runtime compatibility
	verItems, needMigrate := ValidateUpgradeVersionAndRuntime(cluster.Version, req.Version, cluster.SpecRuntime.RuntimeType)
	res.NeedRuntimeMigrate = needMigrate
	res.Items = append(res.Items, verItems...)

	// 3. Target manifest & etcd upgrade path check
	oldManifest, _ := adm.GetManiFestBy(cluster.Version)
	manifest, err := adm.GetManiFestBy(req.Version)
	if err != nil || manifest.Name == "" {
		res.Items = append(res.Items, dto.ClusterUpgradePreflightItem{
			Name:    "target_manifest",
			Level:   dto.PreflightLevelError,
			Message: fmt.Sprintf("target manifest %q not found in database", req.Version),
		})
	} else if !manifest.IsActive {
		res.Items = append(res.Items, dto.ClusterUpgradePreflightItem{
			Name:    "target_manifest",
			Level:   dto.PreflightLevelWarn,
			Message: fmt.Sprintf("target manifest %q exists but is not active; enable it after syncing offline packages", req.Version),
		})
	} else {
		res.Items = append(res.Items, dto.ClusterUpgradePreflightItem{
			Name:    "target_manifest",
			Level:   dto.PreflightLevelPass,
			Message: fmt.Sprintf("target manifest %q is active", req.Version),
		})
	}
	if etcdItem := ValidateEtcdUpgradePath(oldManifest.GetVars()["etcd_version"], manifest.GetVars()["etcd_version"]); etcdItem != nil {
		res.Items = append(res.Items, *etcdItem)
	}

	// 4. Live K8s API, node readiness/pressure/cgroup v2 compatibility, and blocking PDB check
	liveItems, needCgroupV2 := checkLiveClusterPreflight(&cluster, req.Version, req.AllowCgroupV1)
	res.NeedCgroupV2 = needCgroupV2
	res.Items = append(res.Items, liveItems...)

	// 5. Offline binary & image bundle check in Nexus (best-effort HEAD probes)
	res.Items = append(res.Items, checkOfflineK8sPackage(&cluster, oldManifest.GetVars(), manifest.GetVars(), req.Version))

	for _, item := range res.Items {
		if item.Level == dto.PreflightLevelError {
			res.CanUpgrade = false
			break
		}
	}
	return res, nil
}

func checkLiveClusterPreflight(cluster *model.Cluster, targetVersion string, allowCgroupV1 bool) ([]dto.ClusterUpgradePreflightItem, bool) {
	client, err := clusterUtil.NewClusterClient(cluster)
	if err != nil {
		return []dto.ClusterUpgradePreflightItem{{
			Name:    "cluster_nodes_ready",
			Level:   dto.PreflightLevelError,
			Message: fmt.Sprintf("connect to Kubernetes API failed: %v", err),
		}}, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	nodeList, err := client.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return []dto.ClusterUpgradePreflightItem{{
			Name:    "cluster_nodes_ready",
			Level:   dto.PreflightLevelError,
			Message: fmt.Sprintf("list Kubernetes nodes failed: %v", err),
		}}, false
	}
	items, needCgroupV2 := ValidateNodeSystemCompatibility(nodeList.Items, targetVersion, allowCgroupV1)
	items = append(items, CheckBlockingPDBs(ctx, client))
	return items, needCgroupV2
}

func checkOfflineK8sPackage(cluster *model.Cluster, oldVars, newVars map[string]string, targetVersion string) dto.ClusterUpgradePreflightItem {
	kubeVer := versionUtil.StripSuffix(targetVersion)
	if kubeVer == "" || len(cluster.Nodes) == 0 {
		return dto.ClusterUpgradePreflightItem{
			Name:    "offline_package",
			Level:   dto.PreflightLevelWarn,
			Message: "unable to probe offline package URL (no cluster nodes or target version)",
		}
	}
	reg, err := cluster.Nodes[0].GetRegistry(cluster.Nodes[0].Host.Architecture)
	if err != nil || reg.Hostname == "" || reg.RepoPort == 0 {
		return dto.ClusterUpgradePreflightItem{
			Name:    "offline_package",
			Level:   dto.PreflightLevelWarn,
			Message: "system registry not configured; skipped offline package HEAD probe",
		}
	}
	arch := reg.Architecture
	if arch == "" {
		arch = cluster.Architectures
	}
	if arch == "" {
		arch = "amd64"
	}
	proto := reg.Protocol
	if proto == "" {
		proto = "http"
	}
	baseURL := fmt.Sprintf("%s://%s:%d/repository/oss-proxy", proto, reg.Hostname, reg.RepoPort)
	relPaths := ExpectedOfflineBundlePaths(oldVars, newVars, cluster.SpecRuntime.RuntimeType, targetVersion, arch)

	httpClient := &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
	}

	var missing []string
	var probeErrs []string
	for _, rel := range relPaths {
		pkgURL := baseURL + "/" + rel
		resp, err := httpClient.Head(pkgURL)
		if err != nil {
			probeErrs = append(probeErrs, fmt.Sprintf("%s (%v)", rel, err))
			continue
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			missing = append(missing, fmt.Sprintf("%s (HTTP %d)", rel, resp.StatusCode))
		}
	}

	if len(missing) > 0 {
		return dto.ClusterUpgradePreflightItem{
			Name:    "offline_package",
			Level:   dto.PreflightLevelError,
			Message: fmt.Sprintf("offline bundle missing in %s: %s — run scripts/sync-k8s-offline-bundle.sh --k8s %s --with-recommended-deps", baseURL, strings.Join(missing, ", "), kubeVer),
		}
	}
	if len(probeErrs) > 0 {
		return dto.ClusterUpgradePreflightItem{
			Name:    "offline_package",
			Level:   dto.PreflightLevelWarn,
			Message: fmt.Sprintf("could not probe offline bundle at %s: %s", baseURL, strings.Join(probeErrs, "; ")),
		}
	}
	return dto.ClusterUpgradePreflightItem{
		Name:    "offline_package",
		Level:   dto.PreflightLevelPass,
		Message: fmt.Sprintf("verified %d offline bundle asset(s) at %s (%s)", len(relPaths), baseURL, strings.Join(relPaths, ", ")),
	}
}
