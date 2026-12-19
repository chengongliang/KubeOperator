package proxy

import (
	"net/http"

	"github.com/KubeOperator/KubeOperator/pkg/constant"
	"github.com/KubeOperator/KubeOperator/pkg/db"
	"github.com/KubeOperator/KubeOperator/pkg/dto"
	"github.com/KubeOperator/KubeOperator/pkg/middleware"
	"github.com/KubeOperator/KubeOperator/pkg/model"
	"github.com/KubeOperator/KubeOperator/pkg/service"
	"github.com/kataras/iris/v12"
	"github.com/kataras/iris/v12/context"
)

var (
	keyPrefix            = "Bearer"
	AuthorizationHeader  = "Authorization"
	clusterService       = service.NewClusterService()
	clusterAccessChecker = defaultClusterAccessChecker
)

func RegisterProxy(parent iris.Party) {
	proxy := parent.Party("/proxy")
	proxy.Use(middleware.JWTMiddleware().Serve)
	proxy.Use(middleware.UserMiddleware)
	proxy.Use(ProxyClusterAuthMiddleware)
	proxy.Any("/kubernetes/{cluster_name}/{p:path}", KubernetesClientProxy)
	proxy.Any("/logging/{cluster_name}/{p:path}", LoggingProxy)
	proxy.Any("/loki/{cluster_name}/{p:path}", LokiProxy)
	proxy.Any("/grafana/{cluster_name}/{p:path}", GrafanaProxy)
	proxy.Any("/grafana/{cluster_name}", GrafanaProxy)
	proxy.Any("/chartmuseum/{cluster_name}/{p:path}", ChartmuseumProxy)
	proxy.Any("/prometheus/{cluster_name}/{p:path}", PrometheusProxy)
	proxy.Any("/dashboard/{cluster_name}/{p:path}", DashboardProxy)
	proxy.Any("/registry/{cluster_name}/{p:path}", RegistryProxy)
	proxy.Any("/kubeapps/{cluster_name}/{p:path}", KubeappsProxy)
}

func ProxyClusterAuthMiddleware(ctx context.Context) {
	rawUser := ctx.Values().Get("user")
	user, ok := rawUser.(dto.SessionUser)
	if !ok || user.UserId == "" {
		ctx.StatusCode(http.StatusUnauthorized)
		_, _ = ctx.JSON(&dto.Response{Msg: "unauthorized"})
		ctx.StopExecution()
		return
	}
	if user.IsAdmin {
		ctx.Next()
		return
	}
	clusterName := ctx.Params().Get("cluster_name")
	if clusterName == "" {
		ctx.StatusCode(http.StatusBadRequest)
		_, _ = ctx.JSON(&dto.Response{Msg: "cluster_name is required"})
		ctx.StopExecution()
		return
	}
	allowed, err := clusterAccessChecker(user, clusterName)
	if err != nil {
		ctx.StatusCode(http.StatusInternalServerError)
		_, _ = ctx.JSON(&dto.Response{Msg: err.Error()})
		ctx.StopExecution()
		return
	}
	if !allowed {
		ctx.StatusCode(http.StatusForbidden)
		_, _ = ctx.JSON(&dto.Response{Msg: "forbidden"})
		ctx.StopExecution()
		return
	}
	ctx.Next()
}

func defaultClusterAccessChecker(user dto.SessionUser, clusterName string) (bool, error) {
	var cluster model.Cluster
	if err := db.DB.Where("name = ?", clusterName).First(&cluster).Error; err != nil {
		return false, nil
	}
	var memberCount int
	if err := db.DB.Model(&model.ClusterMember{}).
		Where("cluster_id = ? AND user_id = ?", cluster.ID, user.UserId).
		Count(&memberCount).Error; err != nil {
		return false, err
	}
	if memberCount > 0 {
		return true, nil
	}
	var projectRes model.ProjectResource
	if err := db.DB.Where("resource_id = ? AND resource_type = ?", cluster.ID, constant.ResourceCluster).
		First(&projectRes).Error; err != nil {
		return false, nil
	}
	var pmCount int
	if err := db.DB.Model(&model.ProjectMember{}).
		Where("project_id = ? AND user_id = ? AND role = ?", projectRes.ProjectID, user.UserId, constant.ProjectRoleProjectManager).
		Count(&pmCount).Error; err != nil {
		return false, err
	}
	return pmCount > 0, nil
}
