package controller

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/KubeOperator/KubeOperator/pkg/dto"
	"github.com/kataras/iris/v12"
	"github.com/kataras/iris/v12/mvc"
)

type stubClusterUpgradeService struct {
	lastPreflight dto.ClusterUpgrade
	lastUpgrade   dto.ClusterUpgrade
	lastMigrate   dto.ClusterRuntimeMigrate
}

func (s *stubClusterUpgradeService) Upgrade(u dto.ClusterUpgrade) error {
	s.lastUpgrade = u
	return nil
}

func (s *stubClusterUpgradeService) Preflight(u dto.ClusterUpgrade) (*dto.ClusterUpgradePreflightResult, error) {
	s.lastPreflight = u
	return &dto.ClusterUpgradePreflightResult{
		ClusterName:        u.ClusterName,
		CurrentVersion:     "v1.23.17-ko1",
		TargetVersion:      u.Version,
		RuntimeType:        "docker",
		NeedRuntimeMigrate: true,
		CanUpgrade:         false,
		Items: []dto.ClusterUpgradePreflightItem{
			{Name: "runtime_compatibility", Level: dto.PreflightLevelError, Message: "migrate to containerd first"},
		},
	}, nil
}

func (s *stubClusterUpgradeService) MigrateRuntime(m dto.ClusterRuntimeMigrate) error {
	s.lastMigrate = m
	return nil
}

func TestClusterUpgradeControllerRoutes(t *testing.T) {
	stub := &stubClusterUpgradeService{}
	app := iris.New()
	ctrl := &ClusterController{
		ClusterUpgradeService: stub,
	}
	mvc.New(app.Party("/api/v1/clusters")).Handle(ctrl)
	if err := app.Build(); err != nil {
		t.Fatalf("iris app.Build failed: %v", err)
	}

	// Verify expected POST routes are registered by Iris MVC.
	expectedRoutes := map[string]bool{
		"POST /api/v1/clusters/upgrade":           false,
		"POST /api/v1/clusters/upgrade/preflight": false,
		"POST /api/v1/clusters/runtime/migrate":   false,
	}
	for _, r := range app.GetRoutes() {
		key := r.Method + " " + r.Path
		if _, ok := expectedRoutes[key]; ok {
			expectedRoutes[key] = true
		}
	}
	for k, found := range expectedRoutes {
		if !found {
			t.Fatalf("expected Iris MVC route %q to be registered", k)
		}
	}

	// Dispatch real HTTP POST /api/v1/clusters/upgrade/preflight.
	body, _ := json.Marshal(dto.ClusterUpgrade{
		ClusterName: "demo-cluster",
		Version:     "v1.24.17-ko1",
		Strategy:    dto.UpgradeStrategyRolling,
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/clusters/upgrade/preflight", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200 from /api/v1/clusters/upgrade/preflight, got %d: %s", rec.Code, rec.Body.String())
	}
	var got dto.ClusterUpgradePreflightResult
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal preflight response failed: %v", err)
	}
	if stub.lastPreflight.ClusterName != "demo-cluster" || stub.lastPreflight.Version != "v1.24.17-ko1" {
		t.Fatalf("preflight handler received unexpected payload: %+v", stub.lastPreflight)
	}
	if !got.NeedRuntimeMigrate || got.CanUpgrade {
		t.Fatalf("unexpected preflight response: %+v", got)
	}
}
