package cluster

import (
	"errors"
	"strings"
	"time"

	"github.com/KubeOperator/KubeOperator/pkg/logger"
	"github.com/KubeOperator/KubeOperator/pkg/util/ssh"
	uuid "github.com/satori/go.uuid"
	"k8s.io/apimachinery/pkg/util/wait"
)

// tokenFetchCmd supports both K8s <1.24 auto-created SA secrets and K8s 1.24+
// explicit kubernetes.io/service-account-token secrets (auto-creating ko-admin-token
// if the ko-admin ServiceAccount exists without a static token secret).
const tokenFetchCmd = `sh -c '
set -e
KUBECTL="sudo /usr/local/bin/kubectl"
$KUBECTL -n kube-system get sa ko-admin >/dev/null 2>&1
TOKEN=$($KUBECTL -n kube-system get secret ko-admin-token -o jsonpath="{.data.token}" 2>/dev/null | base64 -d 2>/dev/null || true)
if [ -z "$TOKEN" ]; then
  LEGACY=$($KUBECTL -n kube-system get secret -o name 2>/dev/null | grep "^secret/ko-admin" | head -n 1 || true)
  if [ -n "$LEGACY" ]; then
    TOKEN=$($KUBECTL -n kube-system get "$LEGACY" -o jsonpath="{.data.token}" 2>/dev/null | base64 -d 2>/dev/null || true)
  fi
fi
if [ -z "$TOKEN" ]; then
  $KUBECTL apply -f - >/dev/null 2>&1 <<EOF
apiVersion: v1
kind: Secret
metadata:
  name: ko-admin-token
  namespace: kube-system
  annotations:
    kubernetes.io/service-account.name: ko-admin
type: kubernetes.io/service-account-token
EOF
  sleep 1
  TOKEN=$($KUBECTL -n kube-system get secret ko-admin-token -o jsonpath="{.data.token}" 2>/dev/null | base64 -d 2>/dev/null || true)
fi
printf "%s" "$TOKEN"
'`

func GetClusterToken(client ssh.Interface) (string, error) {
	result := ""
	if err := wait.Poll(5*time.Second, 1*time.Minute, func() (done bool, err error) {
		buf, err := client.CombinedOutput(tokenFetchCmd)
		token := strings.TrimSpace(string(buf))
		if err != nil || token == "" {
			logger.Log.Error("can not get kubernetes token ,retry after 5 second")
			return false, nil
		}
		result = token
		return true, nil
	}); err != nil {
		return "", err
	}
	return result, nil
}

func GetClusterTokenWithoutRetry(client ssh.Interface) (string, error) {
	buf, err := client.CombinedOutput(tokenFetchCmd)
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(string(buf))
	if token == "" {
		return "", errors.New("kubernetes token is empty")
	}
	return token, nil
}

func GenerateKubeadmToken() string {
	return uuid.NewV4().String()
}
