package service

import (
	"context"
	"crypto/tls"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/KubeOperator/KubeOperator/pkg/constant"
	"github.com/KubeOperator/KubeOperator/pkg/dto"
	"github.com/KubeOperator/KubeOperator/pkg/model"
	"github.com/KubeOperator/KubeOperator/pkg/service/cluster/adm"
	clusterUtil "github.com/KubeOperator/KubeOperator/pkg/util/cluster"
	versionUtil "github.com/KubeOperator/KubeOperator/pkg/util/version"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ValidateUpgradeVersionAndRuntime performs deterministic version-skew and runtime compatibility checks.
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
				Message: "Kubernetes 1.27 removes --container-runtime=remote kubelet flag; rolling upgrade playbook will clean legacy flags automatically",
			})
		}
	}

	return items, needRuntimeMigrate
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

	// 3. Target manifest check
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

	// 4. Live K8s API & node readiness check
	res.Items = append(res.Items, checkLiveClusterNodesReady(&cluster))

	// 5. Offline binary package check in Nexus (best-effort HEAD probe)
	res.Items = append(res.Items, checkOfflineK8sPackage(&cluster, req.Version))

	for _, item := range res.Items {
		if item.Level == dto.PreflightLevelError {
			res.CanUpgrade = false
			break
		}
	}
	return res, nil
}

func checkLiveClusterNodesReady(cluster *model.Cluster) dto.ClusterUpgradePreflightItem {
	client, err := clusterUtil.NewClusterClient(cluster)
	if err != nil {
		return dto.ClusterUpgradePreflightItem{
			Name:    "cluster_nodes_ready",
			Level:   dto.PreflightLevelError,
			Message: fmt.Sprintf("connect to Kubernetes API failed: %v", err),
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	nodeList, err := client.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return dto.ClusterUpgradePreflightItem{
			Name:    "cluster_nodes_ready",
			Level:   dto.PreflightLevelError,
			Message: fmt.Sprintf("list Kubernetes nodes failed: %v", err),
		}
	}
	var notReady []string
	for _, n := range nodeList.Items {
		if !clusterUtil.IsNodeReady(n) {
			notReady = append(notReady, n.Name)
		}
	}
	if len(notReady) > 0 {
		return dto.ClusterUpgradePreflightItem{
			Name:    "cluster_nodes_ready",
			Level:   dto.PreflightLevelError,
			Message: fmt.Sprintf("%d node(s) are NotReady: %s", len(notReady), strings.Join(notReady, ", ")),
		}
	}
	return dto.ClusterUpgradePreflightItem{
		Name:    "cluster_nodes_ready",
		Level:   dto.PreflightLevelPass,
		Message: fmt.Sprintf("all %d Kubernetes nodes are Ready", len(nodeList.Items)),
	}
}

func checkOfflineK8sPackage(cluster *model.Cluster, targetVersion string) dto.ClusterUpgradePreflightItem {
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
	pkgURL := fmt.Sprintf("%s://%s:%d/repository/oss-proxy/k8s/%s/%s/k8s.tar.gz", proto, reg.Hostname, reg.RepoPort, kubeVer, arch)

	httpClient := &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
	}
	resp, err := httpClient.Head(pkgURL)
	if err != nil {
		return dto.ClusterUpgradePreflightItem{
			Name:    "offline_package",
			Level:   dto.PreflightLevelWarn,
			Message: fmt.Sprintf("could not probe %s: %v", pkgURL, err),
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		return dto.ClusterUpgradePreflightItem{
			Name:    "offline_package",
			Level:   dto.PreflightLevelPass,
			Message: fmt.Sprintf("offline package verified at %s", pkgURL),
		}
	}
	return dto.ClusterUpgradePreflightItem{
		Name:    "offline_package",
		Level:   dto.PreflightLevelError,
		Message: fmt.Sprintf("offline package missing (HTTP %d): %s — sync bundle to Nexus binary-k8s-raw first", resp.StatusCode, pkgURL),
	}
}
