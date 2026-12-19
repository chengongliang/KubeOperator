package adm

import (
	"io"
	"testing"

	"github.com/KubeOperator/KubeOperator/pkg/constant"
	"github.com/KubeOperator/kobe/api"
)

type mockKobe struct {
	vars map[string]string
}

func (m *mockKobe) RunPlaybook(name, tag string) (string, error) { return "id-1", nil }
func (m *mockKobe) Watch(writer io.Writer, taskId string) error  { return nil }
func (m *mockKobe) GetResult(taskId string) (*api.Result, error) {
	return &api.Result{Finished: true, Success: true, Content: `{"plays":[]}`}, nil
}
func (m *mockKobe) SetVar(key, value string) {
	if m.vars == nil {
		m.vars = map[string]string{}
	}
	m.vars[key] = value
}

func TestGetUpgradeCurrentTaskAppendsFirstDetail(t *testing.T) {
	ca := NewClusterAdm()
	helper := &AnsibleHelper{}
	task := ca.getUpgradeCurrentTask(helper)
	if task == nil {
		t.Fatalf("expected non-nil initial task")
	}
	if len(helper.LogDetail) != 1 {
		t.Fatalf("expected LogDetail length 1, got %d", len(helper.LogDetail))
	}
	if helper.LogDetail[0].Task != task.Task || helper.LogDetail[0].Status != constant.TaskLogStatusRunning {
		t.Fatalf("unexpected initial LogDetail: %+v", helper.LogDetail[0])
	}
}

func TestEnsureUpgradeKubernetesNoPanicWithoutHyphen(t *testing.T) {
	ca := NewClusterAdm()
	mk := &mockKobe{}
	helper := &AnsibleHelper{
		ClusterUpgradeVersion: "v1.28.15",
		Kobe:                  mk,
	}
	// StripSuffix should handle versions without "-" without panicking.
	if err := ca.EnsureUpgradeKubernetes(helper); err != nil {
		t.Fatalf("EnsureUpgradeKubernetes failed: %v", err)
	}
	if got := mk.vars["kube_upgrade_version"]; got != "v1.28.15" {
		t.Fatalf("expected kube_upgrade_version=v1.28.15, got %q", got)
	}
}
