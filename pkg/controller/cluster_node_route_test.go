package controller

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/KubeOperator/KubeOperator/pkg/dto"
	"github.com/kataras/iris/v12"
	"github.com/kataras/iris/v12/mvc"
)

type stubClusterNodeService struct {
	lastSyncCluster string
	syncResult      *dto.NodeSyncResult
}

func (s *stubClusterNodeService) Get(clusterName, name string) (*dto.Node, error) {
	return &dto.Node{}, nil
}
func (s *stubClusterNodeService) List(clusterName string) ([]dto.Node, error) { return nil, nil }
func (s *stubClusterNodeService) Batch(clusterName string, batch dto.NodeBatch) error {
	return nil
}
func (s *stubClusterNodeService) Recreate(clusterName string, batch dto.NodeBatch) error {
	return nil
}
func (s *stubClusterNodeService) Page(num, size int, isPolling, clusterName string) (*dto.NodePage, error) {
	return &dto.NodePage{}, nil
}
func (s *stubClusterNodeService) SyncMissing(clusterName string) (*dto.NodeSyncResult, error) {
	s.lastSyncCluster = clusterName
	return s.syncResult, nil
}

func TestClusterNodeSyncRoute(t *testing.T) {
	stub := &stubClusterNodeService{
		syncResult: &dto.NodeSyncResult{
			RemovedNodes: []string{"demo-worker-10", "demo-worker-11"},
			SkippedNodes: []string{},
		},
	}
	app := iris.New()
	ctrl := &ClusterController{
		ClusterNodeService: stub,
	}
	mvc.New(app.Party("/api/v1/clusters")).Handle(ctrl)
	if err := app.Build(); err != nil {
		t.Fatalf("iris app.Build failed: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/clusters/node/sync/kubesphere-ofc", nil)
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200 from /api/v1/clusters/node/sync/{clusterName}, got %d: %s", rec.Code, rec.Body.String())
	}
	if stub.lastSyncCluster != "kubesphere-ofc" {
		t.Fatalf("expected clusterName=kubesphere-ofc, got %q", stub.lastSyncCluster)
	}
	var got dto.NodeSyncResult
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal sync result failed: %v", err)
	}
	if len(got.RemovedNodes) != 2 || got.RemovedNodes[0] != "demo-worker-10" {
		t.Fatalf("unexpected sync result: %+v", got)
	}
}
