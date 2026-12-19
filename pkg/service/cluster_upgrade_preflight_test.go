package service

import (
	"testing"

	"github.com/KubeOperator/KubeOperator/pkg/dto"
	"github.com/KubeOperator/KubeOperator/pkg/model"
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
