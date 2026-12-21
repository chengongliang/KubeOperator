package service

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/KubeOperator/KubeOperator/pkg/dto"
	"github.com/KubeOperator/KubeOperator/pkg/model"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestValidateUpgradeVersionAndRuntime(t *testing.T) {
	cases := []struct {
		name               string
		current            string
		target             string
		runtime            string
		wantError          bool
		wantNeedMigrate    bool
		wantItemWithLevel  map[string]string
	}{
		{
			name:    "same minor patch upgrade on docker",
			current: "v1.22.12-ko1",
			target:  "v1.22.16-ko1",
			runtime: "docker",
			wantItemWithLevel: map[string]string{
				"version_skew":          dto.PreflightLevelPass,
				"runtime_compatibility": dto.PreflightLevelPass,
			},
		},
		{
			name:    "adjacent minor +1 on docker (<1.24)",
			current: "v1.22.16-ko1",
			target:  "v1.23.17-ko1",
			runtime: "docker",
			wantItemWithLevel: map[string]string{
				"version_skew":          dto.PreflightLevelPass,
				"runtime_compatibility": dto.PreflightLevelPass,
			},
		},
		{
			name:      "skip minor +2 forbidden",
			current:   "v1.22.16-ko1",
			target:    "v1.24.17-ko1",
			runtime:   "containerd",
			wantError: true,
			wantItemWithLevel: map[string]string{
				"version_skew": dto.PreflightLevelError,
			},
		},
		{
			name:      "downgrade forbidden",
			current:   "v1.23.17-ko1",
			target:    "v1.22.16-ko1",
			runtime:   "containerd",
			wantError: true,
			wantItemWithLevel: map[string]string{
				"version_skew": dto.PreflightLevelError,
			},
		},
		{
			name:      "same version forbidden",
			current:   "v1.22.16-ko1",
			target:    "v1.22.16-ko1",
			runtime:   "docker",
			wantError: true,
			wantItemWithLevel: map[string]string{
				"version_skew": dto.PreflightLevelError,
			},
		},
		{
			name:            "docker blocked on K8s 1.24 with needRuntimeMigrate",
			current:         "v1.23.17-ko1",
			target:          "v1.24.17-ko1",
			runtime:         "docker",
			wantError:       true,
			wantNeedMigrate: true,
			wantItemWithLevel: map[string]string{
				"version_skew":          dto.PreflightLevelPass,
				"runtime_compatibility": dto.PreflightLevelError,
			},
		},
		{
			name:    "containerd allowed on K8s 1.24",
			current: "v1.23.17-ko1",
			target:  "v1.24.17-ko1",
			runtime: "containerd",
			wantItemWithLevel: map[string]string{
				"version_skew":          dto.PreflightLevelPass,
				"runtime_compatibility": dto.PreflightLevelPass,
			},
		},
		{
			name:    "K8s 1.25 emits breaking-change advisory warning",
			current: "v1.24.17-ko1",
			target:  "v1.25.16-ko1",
			runtime: "containerd",
			wantItemWithLevel: map[string]string{
				"version_skew":             dto.PreflightLevelPass,
				"k8s_125_breaking_changes": dto.PreflightLevelWarn,
			},
		},
		{
			name:    "K8s 1.27 emits kubelet flag advisory warning",
			current: "v1.26.15-ko1",
			target:  "v1.27.16-ko1",
			runtime: "containerd",
			wantItemWithLevel: map[string]string{
				"version_skew":          dto.PreflightLevelPass,
				"k8s_127_kubelet_flags": dto.PreflightLevelWarn,
			},
		},
		{
			name:    "K8s 1.27 to 1.28 passes cleanly",
			current: "v1.27.16-ko1",
			target:  "v1.28.15-ko1",
			runtime: "containerd",
			wantItemWithLevel: map[string]string{
				"version_skew":          dto.PreflightLevelPass,
				"runtime_compatibility": dto.PreflightLevelPass,
			},
		},
		{
			name:    "K8s 1.28 to 1.29 emits flowcontrol and udpIdleTimeout warning",
			current: "v1.28.15-ko1",
			target:  "v1.29.15-ko1",
			runtime: "containerd",
			wantItemWithLevel: map[string]string{
				"version_skew":             dto.PreflightLevelPass,
				"k8s_129_breaking_changes": dto.PreflightLevelWarn,
			},
		},
		{
			name:    "K8s 1.29 to 1.30 emits kubeadm UpgradeConfiguration warning",
			current: "v1.29.15-ko1",
			target:  "v1.30.14-ko1",
			runtime: "containerd",
			wantItemWithLevel: map[string]string{
				"version_skew":                   dto.PreflightLevelPass,
				"k8s_130_kubeadm_upgrade_config": dto.PreflightLevelWarn,
			},
		},
		{
			name:    "K8s 1.30 to 1.31 emits v1beta4 migration warning",
			current: "v1.30.14-ko1",
			target:  "v1.31.14-ko1",
			runtime: "containerd",
			wantItemWithLevel: map[string]string{
				"version_skew":              dto.PreflightLevelPass,
				"k8s_131_v1beta4_migration": dto.PreflightLevelWarn,
			},
		},
		{
			name:    "K8s 1.31 to 1.32 emits containerd v2 warning",
			current: "v1.31.14-ko1",
			target:  "v1.32.13-ko1",
			runtime: "containerd",
			wantItemWithLevel: map[string]string{
				"version_skew":          dto.PreflightLevelPass,
				"k8s_132_containerd_v2": dto.PreflightLevelWarn,
			},
		},
		{
			name:    "K8s 1.33 to 1.34 emits etcd 3.6 warning",
			current: "v1.33.13-ko1",
			target:  "v1.34.13-ko1",
			runtime: "containerd",
			wantItemWithLevel: map[string]string{
				"version_skew":    dto.PreflightLevelPass,
				"k8s_134_etcd_36": dto.PreflightLevelWarn,
			},
		},
		{
			name:    "K8s 1.34 to 1.35 emits cgroup v2 warning",
			current: "v1.34.13-ko1",
			target:  "v1.35.12-ko1",
			runtime: "containerd",
			wantItemWithLevel: map[string]string{
				"version_skew":      dto.PreflightLevelPass,
				"k8s_135_cgroup_v2": dto.PreflightLevelWarn,
			},
		},
		{
			name:    "K8s 1.36 to 1.37 emits v1beta3 removed and etcd 3.7 warning",
			current: "v1.36.8-ko1",
			target:  "v1.37.4-ko1",
			runtime: "containerd",
			wantItemWithLevel: map[string]string{
				"version_skew":            dto.PreflightLevelPass,
				"k8s_137_v1beta3_removed": dto.PreflightLevelWarn,
			},
		},
		{
			name:    "K8s 1.37 to 1.38 latest passes with advisory",
			current: "v1.37.4-ko1",
			target:  "v1.38.0-ko1",
			runtime: "containerd",
			wantItemWithLevel: map[string]string{
				"version_skew":           dto.PreflightLevelPass,
				"k8s_138_latest_release": dto.PreflightLevelWarn,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			items, needMigrate := ValidateUpgradeVersionAndRuntime(tc.current, tc.target, tc.runtime)
			if needMigrate != tc.wantNeedMigrate {
				t.Fatalf("needRuntimeMigrate = %v, want %v", needMigrate, tc.wantNeedMigrate)
			}
			gotErr := false
			byName := map[string]string{}
			for _, it := range items {
				byName[it.Name] = it.Level
				if it.Level == dto.PreflightLevelError {
					gotErr = true
				}
			}
			if gotErr != tc.wantError {
				t.Fatalf("hasError = %v, want %v (items=%+v)", gotErr, tc.wantError, items)
			}
			for k, wantLvl := range tc.wantItemWithLevel {
				if byName[k] != wantLvl {
					t.Fatalf("item %q level = %q, want %q (all=%+v)", k, byName[k], wantLvl, items)
				}
			}
		})
	}
}

func TestParseInventoryForTargets(t *testing.T) {
	c := model.Cluster{Name: "test-cluster"}
	inv := c.ParseInventoryForTargets([]string{"worker-1", "worker-2"})

	foundTarget := false
	foundMaster := false
	foundEtcd := false
	for _, g := range inv.Groups {
		switch g.Name {
		case "upgrade-target":
			foundTarget = true
			if len(g.Hosts) != 2 || g.Hosts[0] != "worker-1" || g.Hosts[1] != "worker-2" {
				t.Fatalf("unexpected upgrade-target hosts: %v", g.Hosts)
			}
		case "kube-master":
			foundMaster = true
		case "etcd":
			foundEtcd = true
		}
	}
	if !foundTarget || !foundMaster || !foundEtcd {
		t.Fatalf("expected upgrade-target, kube-master, and etcd groups to exist (found=%v,%v,%v)", foundTarget, foundMaster, foundEtcd)
	}
}

func TestValidateEtcdUpgradePath(t *testing.T) {
	if got := ValidateEtcdUpgradePath("v3.5.12", "v3.6.5"); got == nil || got.Level != dto.PreflightLevelError {
		t.Fatalf("expected error jumping etcd v3.5.12 -> v3.6.5, got %+v", got)
	}
	if got := ValidateEtcdUpgradePath("v3.5.37", "v3.6.5"); got == nil || got.Level != dto.PreflightLevelPass {
		t.Fatalf("expected pass upgrading etcd v3.5.37 -> v3.6.5, got %+v", got)
	}
	if got := ValidateEtcdUpgradePath("v3.5.37", "v3.7.0"); got == nil || got.Level != dto.PreflightLevelError {
		t.Fatalf("expected error skipping etcd minor v3.5.37 -> v3.7.0, got %+v", got)
	}
	if got := ValidateEtcdUpgradePath("v3.6.8", "v3.7.0"); got == nil || got.Level != dto.PreflightLevelPass {
		t.Fatalf("expected pass upgrading etcd v3.6.8 -> v3.7.0, got %+v", got)
	}
	if got := ValidateEtcdUpgradePath("v3.6.8", "v3.6.8"); got != nil {
		t.Fatalf("expected nil when etcd version unchanged, got %+v", got)
	}
}

func TestValidateNodeSystemCompatibility(t *testing.T) {
	readyCond := corev1.NodeCondition{Type: corev1.NodeReady, Status: corev1.ConditionTrue}
	nodes := []corev1.Node{
		{
			ObjectMeta: metav1.ObjectMeta{Name: "cloud-el7"},
			Status: corev1.NodeStatus{
				Conditions: []corev1.NodeCondition{readyCond, {Type: corev1.NodeDiskPressure, Status: corev1.ConditionTrue}},
				NodeInfo:   corev1.NodeSystemInfo{KernelVersion: "3.10.0-1160.el7.x86_64"},
			},
		},
		{
			ObjectMeta: metav1.ObjectMeta{
				Name:   "edge-legacy",
				Labels: map[string]string{"node-role.kubernetes.io/edge": ""},
			},
			Status: corev1.NodeStatus{
				Conditions: []corev1.NodeCondition{readyCond},
				NodeInfo:   corev1.NodeSystemInfo{KernelVersion: "4.14.0-legacy"},
			},
		},
	}

	// K8s 1.35 blocks legacy cloud kernel when allowCgroupV1=false
	items, needCgroupV2 := ValidateNodeSystemCompatibility(nodes, "v1.35.12-ko1", false)
	if !needCgroupV2 {
		t.Fatalf("expected needCgroupV2=true for 3.10 kernel on K8s 1.35")
	}
	byName := map[string]dto.ClusterUpgradePreflightItem{}
	for _, it := range items {
		byName[it.Name] = it
	}
	if byName["cgroup_v2_compatibility"].Level != dto.PreflightLevelError {
		t.Fatalf("expected cgroup_v2_compatibility ERROR, got %+v", byName["cgroup_v2_compatibility"])
	}
	if strings.Contains(byName["cgroup_v2_compatibility"].Message, "edge-legacy") {
		t.Fatalf("expected edge node to be excluded from cloud kernel check, got %q", byName["cgroup_v2_compatibility"].Message)
	}
	if byName["node_resource_pressure"].Level != dto.PreflightLevelWarn {
		t.Fatalf("expected node_resource_pressure WARN, got %+v", byName["node_resource_pressure"])
	}

	// K8s 1.35 downgrades to WARN when allowCgroupV1=true
	itemsAllow, need2 := ValidateNodeSystemCompatibility(nodes, "v1.35.12-ko1", true)
	if !need2 {
		t.Fatalf("expected needCgroupV2=true even when overridden")
	}
	for _, it := range itemsAllow {
		if it.Name == "cgroup_v2_compatibility" && it.Level != dto.PreflightLevelWarn {
			t.Fatalf("expected WARN with allowCgroupV1=true, got %+v", it)
		}
	}

	// Modern kernel 6.8 + edge node passes cleanly on K8s 1.38
	modernNodes := []corev1.Node{
		{
			ObjectMeta: metav1.ObjectMeta{Name: "cloud-el9"},
			Status: corev1.NodeStatus{
				Conditions: []corev1.NodeCondition{readyCond},
				NodeInfo:   corev1.NodeSystemInfo{KernelVersion: "6.8.0-45-generic"},
			},
		},
		nodes[1],
	}
	modernItems, needModern := ValidateNodeSystemCompatibility(modernNodes, "v1.38.0-ko1", false)
	if needModern {
		t.Fatalf("expected needCgroupV2=false for modern cloud nodes")
	}
	for _, it := range modernItems {
		if it.Level == dto.PreflightLevelError {
			t.Fatalf("unexpected error for modern nodes: %+v", it)
		}
	}
}

func TestCheckBlockingPDBs(t *testing.T) {
	ctx := context.Background()
	client := fake.NewSimpleClientset(
		&policyv1.PodDisruptionBudget{
			ObjectMeta: metav1.ObjectMeta{Name: "healthy-pdb", Namespace: "default"},
			Status:     policyv1.PodDisruptionBudgetStatus{ExpectedPods: 3, DisruptionsAllowed: 1},
		},
		&policyv1.PodDisruptionBudget{
			ObjectMeta: metav1.ObjectMeta{Name: "hdfs-nn", Namespace: "qt"},
			Status:     policyv1.PodDisruptionBudgetStatus{ExpectedPods: 1, DisruptionsAllowed: 0},
		},
	)
	res := CheckBlockingPDBs(ctx, client)
	if res.Level != dto.PreflightLevelWarn || !strings.Contains(res.Message, "qt/hdfs-nn") {
		t.Fatalf("expected blocking PDB warning mentioning qt/hdfs-nn, got %+v", res)
	}
}

func TestBuildUpgradeRoadmapAndExpectedBundles(t *testing.T) {
	manifests := []dto.ClusterManifest{
		{
			Name:     "v1.28.15-ko1",
			Version:  "v1.28.15",
			IsActive: true,
			CoreVars: []dto.NameVersion{{Name: "kubernetes", Version: "v1.28.15"}, {Name: "etcd", Version: "v3.5.12"}, {Name: "containerd", Version: "1.7.13"}},
		},
		{
			Name:     "v1.29.10-ko1",
			Version:  "v1.29.10",
			IsActive: false,
			CoreVars: []dto.NameVersion{{Name: "kubernetes", Version: "v1.29.10"}, {Name: "etcd", Version: "v3.5.16"}, {Name: "containerd", Version: "1.7.36"}},
		},
		{
			Name:     "v1.29.15-ko1",
			Version:  "v1.29.15",
			IsActive: true,
			CoreVars: []dto.NameVersion{{Name: "kubernetes", Version: "v1.29.15"}, {Name: "etcd", Version: "v3.5.16"}, {Name: "containerd", Version: "1.7.36"}},
		},
		{
			Name:     "v1.38.0-ko1",
			Version:  "v1.38.0",
			IsActive: false,
			CoreVars: []dto.NameVersion{{Name: "kubernetes", Version: "v1.38.0"}, {Name: "etcd", Version: "v3.7.3"}, {Name: "containerd", Version: "2.4.3"}},
		},
	}

	roadmap, latest := BuildUpgradeRoadmap("v1.28.15-ko1", manifests)
	if latest != "v1.38.0-ko1" {
		t.Fatalf("latest = %q, want v1.38.0-ko1", latest)
	}
	if len(roadmap) != 3 {
		t.Fatalf("expected 3 roadmap entries (1.28, best 1.29, 1.38), got %d: %+v", len(roadmap), roadmap)
	}
	if !roadmap[0].IsCurrent || roadmap[0].Version != "v1.28.15-ko1" {
		t.Fatalf("unexpected current roadmap step: %+v", roadmap[0])
	}
	if !roadmap[1].IsNext || roadmap[1].Version != "v1.29.15-ko1" {
		t.Fatalf("expected highest 1.29 patch as next step, got %+v", roadmap[1])
	}
	if roadmap[2].Version != "v1.38.0-ko1" || len(roadmap[2].Milestones) == 0 {
		t.Fatalf("expected v1.38.0-ko1 with milestones, got %+v", roadmap[2])
	}

	paths := ExpectedOfflineBundlePaths(
		map[string]string{"etcd_version": "v3.5.12", "containerd_version": "1.7.13"},
		map[string]string{"etcd_version": "v3.5.16", "containerd_version": "1.7.36"},
		"containerd",
		"v1.29.15-ko1",
		"amd64",
	)
	wantPaths := []string{
		"k8s/v1.29.15/amd64/k8s.tar.gz",
		"k8s/v1.29.15/amd64/pause.tar",
		"etcd/v3.5.16/amd64/etcd-v3.5.16-linux-amd64.tar.gz",
		"containerd/1.7.36/amd64/containerd-1.7.36-linux-amd64.tar.gz",
	}
	if !reflect.DeepEqual(paths, wantPaths) {
		t.Fatalf("ExpectedOfflineBundlePaths mismatch:\n got: %v\nwant: %v", paths, wantPaths)
	}
}
