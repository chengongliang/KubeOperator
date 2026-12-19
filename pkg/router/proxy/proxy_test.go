package proxy

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/KubeOperator/KubeOperator/pkg/dto"
	"github.com/kataras/iris/v12"
	"github.com/kataras/iris/v12/context"
)

func TestProxyClusterAuthMiddleware(t *testing.T) {
	origChecker := clusterAccessChecker
	defer func() { clusterAccessChecker = origChecker }()

	clusterAccessChecker = func(user dto.SessionUser, clusterName string) (bool, error) {
		return user.UserId == "u-allowed" && clusterName == "demo-cluster", nil
	}

	buildApp := func(injectUser *dto.SessionUser) *iris.Application {
		app := iris.New()
		p := app.Party("/proxy")
		if injectUser != nil {
			u := *injectUser
			p.Use(func(ctx context.Context) {
				ctx.Values().Set("user", u)
				ctx.Next()
			})
		}
		p.Use(ProxyClusterAuthMiddleware)
		p.Get("/kubernetes/{cluster_name}/{p:path}", func(ctx context.Context) {
			ctx.StatusCode(http.StatusOK)
			_, _ = ctx.WriteString("ok")
		})
		if err := app.Build(); err != nil {
			t.Fatalf("app.Build failed: %v", err)
		}
		return app
	}

	cases := []struct {
		name     string
		user     *dto.SessionUser
		path     string
		wantCode int
	}{
		{
			name:     "unauthenticated blocked",
			user:     nil,
			path:     "/proxy/kubernetes/demo-cluster/api/v1/secrets",
			wantCode: http.StatusUnauthorized,
		},
		{
			name:     "admin allowed",
			user:     &dto.SessionUser{UserId: "u-admin", IsAdmin: true},
			path:     "/proxy/kubernetes/other-cluster/api/v1/nodes",
			wantCode: http.StatusOK,
		},
		{
			name:     "authorized cluster member allowed",
			user:     &dto.SessionUser{UserId: "u-allowed", IsAdmin: false},
			path:     "/proxy/kubernetes/demo-cluster/api/v1/nodes",
			wantCode: http.StatusOK,
		},
		{
			name:     "unauthorized user forbidden",
			user:     &dto.SessionUser{UserId: "u-denied", IsAdmin: false},
			path:     "/proxy/kubernetes/demo-cluster/api/v1/secrets",
			wantCode: http.StatusForbidden,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app := buildApp(tc.user)
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			rec := httptest.NewRecorder()
			app.ServeHTTP(rec, req)
			if rec.Code != tc.wantCode {
				t.Fatalf("status = %d, want %d (body=%s)", rec.Code, tc.wantCode, rec.Body.String())
			}
		})
	}
}
