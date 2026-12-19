package proxy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"

	"github.com/KubeOperator/KubeOperator/pkg/constant"
	"github.com/KubeOperator/KubeOperator/pkg/controller/kolog"
	"github.com/KubeOperator/KubeOperator/pkg/repository"
	clusterUtil "github.com/KubeOperator/KubeOperator/pkg/util/cluster"
	"github.com/kataras/iris/v12"
	"github.com/kataras/iris/v12/context"
	"k8s.io/client-go/rest"
)

func KubernetesClientProxy(ctx context.Context) {
	clusterName := ctx.Params().Get("cluster_name")
	proxyPath := ctx.Params().Get("p")

	cluteterRepo := repository.NewClusterRepository()
	cluster, err := cluteterRepo.GetWithPreload(clusterName, []string{"SpecConf", "Secret", "Nodes", "Nodes.Host", "Nodes.Host.Credential"})
	if err != nil {
		_, _ = ctx.JSON(iris.StatusInternalServerError)
		return
	}

	availableHost, err := clusterUtil.LoadAvailableHost(&cluster)
	if err != nil {
		_, _ = ctx.JSON(iris.StatusInternalServerError)
		return
	}
	u, err := url.Parse(fmt.Sprintf("https://%s", availableHost))
	if err != nil {
		_, _ = ctx.JSON(iris.StatusInternalServerError)
		return
	}
	conf, err := clusterUtil.LoadConnConf(&cluster, availableHost)
	if err != nil {
		_, _ = ctx.JSON(iris.StatusInternalServerError)
		return
	}
	tls2, err := rest.TransportFor(conf)
	if err != nil {
		_, _ = ctx.JSON(iris.StatusInternalServerError)
		return
	}
	proxy := httputil.NewSingleHostReverseProxy(u)
	ctx.Request().URL.Path = proxyPath
	proxy.Transport = tls2
	proxy.ModifyResponse = func(response *http.Response) error {
		if response.StatusCode == http.StatusUnauthorized {
			response.StatusCode = http.StatusInternalServerError
		}
		return nil
	}
	if ctx.Method() != http.MethodGet {
		saveSystemLogs(ctx, clusterName)
	}

	proxy.ServeHTTP(ctx.ResponseWriter(), ctx.Request())
}

func saveSystemLogs(ctx context.Context, clusterName string) {
	var (
		bodyStruct interface{}
		tmpPath    string
		askModule  string
		askParam   string
		valueMap   map[string]interface{}
	)

	operator := ctx.Values().GetString("operator")
	_ = ctx.ReadJSON(&bodyStruct)
	if bodyStruct != nil {
		buf, _ := json.Marshal(bodyStruct)
		ctx.Request().Body = io.NopCloser(bytes.NewBuffer(buf))
		valueMap, _ = bodyStruct.(map[string]interface{})
	}

	proxyPath := ctx.Params().Get("p")
	if idx := strings.Index(proxyPath, "/v1/"); idx >= 0 {
		tmpPath = proxyPath[idx+4:]
	} else {
		tmpPath = strings.TrimPrefix(proxyPath, "/")
	}
	if strings.Contains(tmpPath, "/") {
		itemvalue := strings.Split(tmpPath, "/")
		if len(itemvalue) < 4 {
			askModule = itemvalue[0]
			if len(itemvalue) == 2 {
				askParam = itemvalue[1]
			}
		}
	} else {
		askModule = tmpPath
	}

	switch askModule {
	case "storageclasses":
		goSaveLogs(askParam, clusterName, operator, constant.DELETE_CLUSTER_STORAGE_CLASS, constant.CREATE_CLUSTER_STORAGE_CLASS, valueMap)
	case "namespaces":
		goSaveLogs(askParam, clusterName, operator, constant.DELETE_CLUSTER_NAMESPACE, constant.CREATE_CLUSTER_NAMESPACE, valueMap)
	case "persistentvolumes":
		goSaveLogs(askParam, clusterName, operator, constant.DELETE_CLUSTER_PVC, constant.CREATE_CLUSTER_PVC, valueMap)
	}
}

func goSaveLogs(askParam, clusterName, operator, deleteConstant, createConstant string, valueMap map[string]interface{}) {
	if len(askParam) != 0 {
		logStr := clusterName + "-" + askParam
		go kolog.Save(operator, deleteConstant, logStr)
	} else {
		if _, ok := valueMap["metadata"]; ok {
			metadata, isMap := valueMap["metadata"].(map[string]interface{})
			if isMap {
				if _, hasValue := metadata["name"]; hasValue {
					if _, isString := metadata["name"].(string); isString {
						logStr := clusterName + "-" + metadata["name"].(string)
						go kolog.Save(operator, createConstant, logStr)
					}
				}
			}
		}
	}
}
