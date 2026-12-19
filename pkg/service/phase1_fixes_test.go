package service

import (
	"context"
	"testing"

	"github.com/KubeOperator/KubeOperator/pkg/dto"
	"github.com/KubeOperator/KubeOperator/pkg/model"
	clusterUtil "github.com/KubeOperator/KubeOperator/pkg/util/cluster"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestFindMissingNodeIDsByIP(t *testing.T) {
	nodes := []model.ClusterNode{
		{ID: "n1", Host: model.Host{Ip: "10.0.0.1"}},
		{ID: "n2", Host: model.Host{Ip: "10.0.0.2"}},
		{ID: "n3", Host: model.Host{Ip: "10.0.0.3"}},
		{ID: "n4", Host: model.Host{Ip: "10.0.0.4"}},
	}
	missing := findMissingNodeIDsByIP(nodes, []string{"10.0.0.1", "10.0.0.2", "10.0.0.4", ""})
	if len(missing) != 1 || missing[0] != "n3" {
		t.Fatalf("expected only [n3] missing, got %v", missing)
	}
}

func TestIsControlPlaneNode(t *testing.T) {
	cp := v1.Node{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"node-role.kubernetes.io/control-plane": ""}}}
	legacy := v1.Node{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"node-role.kubernetes.io/master": ""}}}
	worker := v1.Node{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"node-role.kubernetes.io/worker": ""}}}

	if !clusterUtil.IsControlPlaneNode(cp) {
		t.Fatalf("expected control-plane node to be recognized")
	}
	if !clusterUtil.IsControlPlaneNode(legacy) {
		t.Fatalf("expected legacy master node to be recognized")
	}
	if clusterUtil.IsControlPlaneNode(worker) {
		t.Fatalf("expected worker node not to be recognized as control-plane")
	}
}

func TestDetectAndEvictPodWithClient(t *testing.T) {
	pod := &v1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "web-0", Namespace: "default"}}

	t.Run("policy/v1 on K8s 1.28", func(t *testing.T) {
		client := fake.NewSimpleClientset(pod)
		client.Resources = []*metav1.APIResourceList{
			{
				GroupVersion: "v1",
				APIResources: []metav1.APIResource{
					{Name: "pods/eviction", Group: "policy", Version: "v1", Kind: "Eviction"},
				},
			},
		}
		if got := DetectEvictionAPIVersion(client); got != "policy/v1" {
			t.Fatalf("got %q, want policy/v1", got)
		}
		if err := EvictPodWithClient(context.Background(), client, "default", "web-0"); err != nil {
			t.Fatalf("EvictPodWithClient(v1) failed: %v", err)
		}
	})

	t.Run("policy/v1beta1 fallback on K8s 1.20", func(t *testing.T) {
		client := fake.NewSimpleClientset(pod)
		client.Resources = []*metav1.APIResourceList{
			{
				GroupVersion: "v1",
				APIResources: []metav1.APIResource{
					{Name: "pods/eviction", Group: "policy", Version: "v1beta1", Kind: "Eviction"},
				},
			},
		}
		if got := DetectEvictionAPIVersion(client); got != "policy/v1beta1" {
			t.Fatalf("got %q, want policy/v1beta1", got)
		}
		if err := EvictPodWithClient(context.Background(), client, "default", "web-0"); err != nil {
			t.Fatalf("EvictPodWithClient(v1beta1) failed: %v", err)
		}
	})
}

func TestManifestGetVarsAndSort(t *testing.T) {
	m := dto.ClusterManifest{
		Name:    "v1.28.15-ko1",
		Version: "v1.28.15",
		CoreVars: []dto.NameVersion{
			{Name: "kubernetes", Version: "v1.28.15"},
			{Name: "containerd", Version: "1.7.13"},
			{Name: "etcd", Version: "v3.5.12"},
		},
		NetworkVars: []dto.NameVersion{
			{Name: "cilium", Version: "v1.14.5"},
		},
		OtherVars: []dto.NameVersion{
			{Name: "dns-cache", Version: "1.22.23"},
			{Name: "npd", Version: "v0.8.15"},
			{Name: "metallb", Version: "v0.13.12"},
		},
	}
	vars := m.GetVars()
	expected := map[string]string{
		"kube_version":       "v1.28.15",
		"containerd_version": "1.7.13",
		"etcd_version":       "v3.5.12",
		"cilium_version":     "v1.14.5",
		"dns_cache_version":  "1.22.23",
		"npd_version":        "v0.8.15",
		"metallb_version":    "v0.13.12",
	}
	for k, want := range expected {
		if vars[k] != want {
			t.Fatalf("vars[%q] = %q, want %q", k, vars[k], want)
		}
	}

	sorted := sortManifest([]dto.ClusterManifest{
		{Name: "v1.20.10-ko1", Version: "v1.20.10"},
		{Name: "v1.22.16-ko1", Version: "v1.22.16"},
		{Name: "v1.28.15-ko1", Version: "v1.28.15"},
		{Name: "v1.22.16-ko2", Version: "v1.22.16"},
		{Version: "v1.22"},
	})
	if sorted[0].Name != "v1.28.15-ko1" || sorted[1].Name != "v1.22.16-ko2" || sorted[2].Name != "v1.22.16-ko1" {
		t.Fatalf("unexpected manifest order: %+v", sorted)
	}
}
