package phases

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/KubeOperator/KubeOperator/pkg/logger"
	"github.com/KubeOperator/KubeOperator/pkg/util/kobe"
	"github.com/spf13/viper"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
)

const (
	PhaseInterval             = 5 * time.Second
	DefaultPhaseTimeoutMinute = 10
)

type Interface interface {
	Name() string
	Run(p kobe.Interface, writer io.Writer) error
}

func RunPlaybookAndGetResult(b kobe.Interface, playbookName, tag string, writer io.Writer) error {
	taskId, err := b.RunPlaybook(playbookName, tag)
	var result kobe.Result
	if err != nil {
		return err
	}
	// 读取 ansible 执行日志
	var watchDone chan struct{}
	if writer != nil {
		watchDone = make(chan struct{})
		go func() {
			defer close(watchDone)
			if watchErr := b.Watch(writer, taskId); watchErr != nil {
				logger.Log.Error(watchErr)
			}
		}()
	}
	defer func() {
		if watchDone != nil {
			select {
			case <-watchDone:
			case <-time.After(10 * time.Second):
			}
		}
	}()
	timeout := viper.GetInt("job.timeout")
	if timeout < DefaultPhaseTimeoutMinute {
		timeout = DefaultPhaseTimeoutMinute
	}
	err = wait.Poll(PhaseInterval, time.Duration(timeout)*time.Minute, func() (done bool, err error) {
		res, err := b.GetResult(taskId)
		if err != nil {
			return true, err
		}
		if res.Finished {
			if res.Success {
				if res.Content != "" {
					if _, parseErr := kobe.ParseResult(res.Content); parseErr != nil {
						return true, parseErr
					}
				}
				return true, nil
			}
			if res.Content != "" {
				result, err = kobe.ParseResult(res.Content)
				if err != nil {
					return true, fmt.Errorf("playbook %s failed (taskId=%s): %s", playbookName, taskId, res.Content)
				}
				result.GatherFailedInfo()
				if len(result.HostFailedInfo) > 0 {
					by, _ := json.Marshal(&result.HostFailedInfo)
					return true, errors.New(string(by))
				}
				return true, fmt.Errorf("playbook %s failed (taskId=%s): %s", playbookName, taskId, res.Content)
			}
			return true, fmt.Errorf("playbook %s failed with empty output (taskId=%s)", playbookName, taskId)
		}
		return false, nil
	})
	return err
}

func WaitForDeployRunning(namespace string, deploymentName string, kubeClient *kubernetes.Clientset) error {
	kubeClient.CoreV1()
	err := wait.Poll(5*time.Second, 2*time.Minute, func() (done bool, err error) {
		d, err := kubeClient.AppsV1().Deployments(namespace).Get(context.TODO(), deploymentName, metav1.GetOptions{})
		if err != nil {
			return true, err
		}
		if d.Status.ReadyReplicas > 0 {
			return true, nil
		}
		return false, nil
	})
	if err != nil {
		return err
	}
	return nil
}

func WaitForDaemonsetRunning(namespace string, daemonsetName string, kubeClient *kubernetes.Clientset) error {
	kubeClient.CoreV1()
	err := wait.Poll(5*time.Second, 2*time.Minute, func() (done bool, err error) {
		d, err := kubeClient.AppsV1().DaemonSets(namespace).Get(context.TODO(), daemonsetName, metav1.GetOptions{})
		if err != nil {
			return true, err
		}
		if d.Status.NumberReady > 0 {
			return true, nil
		}
		return false, nil
	})
	if err != nil {
		return err
	}
	return nil
}

func WaitForStatefulSetsRunning(namespace string, statefulSetsName string, kubeClient *kubernetes.Clientset) error {
	kubeClient.CoreV1()
	err := wait.Poll(5*time.Second, 2*time.Minute, func() (done bool, err error) {
		d, err := kubeClient.AppsV1().StatefulSets(namespace).Get(context.TODO(), statefulSetsName, metav1.GetOptions{})
		if err != nil {
			return true, err
		}
		if d.Status.ReadyReplicas > 0 {
			return true, nil
		}
		return false, nil
	})
	if err != nil {
		return err
	}
	return nil
}
