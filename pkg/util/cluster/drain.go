package cluster

import (
	"context"
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	policyv1beta1 "k8s.io/api/policy/v1beta1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
)

const (
	// MirrorPodAnnotationKey identifies static pods managed directly by kubelet.
	MirrorPodAnnotationKey = "kubernetes.io/config.mirror"
	// KubeadmCRISocketAnnotation is read by kubeadm upgrade node to locate the CRI socket.
	KubeadmCRISocketAnnotation = "kubeadm.alpha.kubernetes.io/cri-socket"
	// ContainerdCRISocket is the standard containerd CRI socket endpoint.
	ContainerdCRISocket = "unix:///run/containerd/containerd.sock"
	// RollingCordonedAnnotation marks nodes cordoned by KubeOperator's rolling orchestrator
	// so checkpointed retries distinguish our own paused cordon from a pre-existing operator cordon.
	RollingCordonedAnnotation = "kubeoperator.io/rolling-cordoned"
)

// DrainOptions controls safe node draining behavior during rolling upgrades and runtime migration.
type DrainOptions struct {
	Timeout            time.Duration
	GracePeriodSeconds int64
	IgnoreDaemonSets   bool
	DeleteEmptyDirData bool
	Force              bool
	PollInterval       time.Duration
	Logf               func(format string, args ...interface{})
}

func (o *DrainOptions) withDefaults() DrainOptions {
	out := *o
	if out.Timeout <= 0 {
		out.Timeout = 5 * time.Minute
	}
	if out.PollInterval <= 0 {
		out.PollInterval = 5 * time.Second
	}
	return out
}

func (o DrainOptions) logf(format string, args ...interface{}) {
	if o.Logf != nil {
		o.Logf(format, args...)
	}
}

// DetectEvictionAPIVersion inspects the cluster's core v1 pods/eviction subresource
// and returns "policy/v1" (K8s 1.22+) or "policy/v1beta1" (K8s <=1.21).
func DetectEvictionAPIVersion(client kubernetes.Interface) string {
	resList, err := client.Discovery().ServerResourcesForGroupVersion("v1")
	if err == nil && resList != nil {
		for _, r := range resList.APIResources {
			if r.Name == "pods/eviction" && r.Group == "policy" {
				if r.Version == "v1" {
					return "policy/v1"
				}
				if r.Version == "v1beta1" {
					return "policy/v1beta1"
				}
			}
		}
	}
	return "policy/v1"
}

// EvictPod evicts a single pod using policy/v1 when supported and falling back to policy/v1beta1.
func EvictPod(ctx context.Context, client kubernetes.Interface, namespace, name string, gracePeriod *int64) error {
	var delOpts *metav1.DeleteOptions
	if gracePeriod != nil && *gracePeriod >= 0 {
		gp := *gracePeriod
		delOpts = &metav1.DeleteOptions{GracePeriodSeconds: &gp}
	}
	now := metav1.NewTime(time.Now())
	if DetectEvictionAPIVersion(client) == "policy/v1beta1" {
		eviction := &policyv1beta1.Eviction{
			TypeMeta: metav1.TypeMeta{
				APIVersion: "policy/v1beta1",
				Kind:       "Eviction",
			},
			ObjectMeta: metav1.ObjectMeta{
				Name:              name,
				Namespace:         namespace,
				CreationTimestamp: now,
			},
			DeleteOptions: delOpts,
		}
		return client.CoreV1().Pods(namespace).EvictV1beta1(ctx, eviction)
	}
	eviction := &policyv1.Eviction{
		TypeMeta: metav1.TypeMeta{
			APIVersion: "policy/v1",
			Kind:       "Eviction",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:              name,
			Namespace:         namespace,
			CreationTimestamp: now,
		},
		DeleteOptions: delOpts,
	}
	return client.CoreV1().Pods(namespace).EvictV1(ctx, eviction)
}

// SetNodeSchedulable cordons (unschedulable=true) or uncordons (unschedulable=false) a node.
// It returns the previous Unschedulable value so callers can preserve pre-existing cordons.
func SetNodeSchedulable(ctx context.Context, client kubernetes.Interface, nodeName string, unschedulable bool) (bool, error) {
	node, err := client.CoreV1().Nodes().Get(ctx, nodeName, metav1.GetOptions{})
	if err != nil {
		return false, fmt.Errorf("get node %s failed: %w", nodeName, err)
	}
	prev := node.Spec.Unschedulable
	if prev == unschedulable {
		return prev, nil
	}
	nodeCopy := node.DeepCopy()
	nodeCopy.Spec.Unschedulable = unschedulable
	if _, err := client.CoreV1().Nodes().Update(ctx, nodeCopy, metav1.UpdateOptions{}); err != nil {
		return prev, fmt.Errorf("set node %s unschedulable=%v failed: %w", nodeName, unschedulable, err)
	}
	return prev, nil
}

// CordonNodeForRolling cordons nodeName for a rolling operation.
// It returns wasPreCordoned=true ONLY when the node was already cordoned by someone else
// (i.e. Unschedulable=true without RollingCordonedAnnotation). Nodes cordoned by an earlier
// paused/failed rolling attempt still carry RollingCordonedAnnotation and return wasPreCordoned=false
// so they are properly uncordoned once the resumed step succeeds.
func CordonNodeForRolling(ctx context.Context, client kubernetes.Interface, nodeName string) (wasPreCordoned bool, err error) {
	node, err := client.CoreV1().Nodes().Get(ctx, nodeName, metav1.GetOptions{})
	if err != nil {
		return false, fmt.Errorf("get node %s failed: %w", nodeName, err)
	}
	if node.Spec.Unschedulable {
		if node.Annotations != nil && node.Annotations[RollingCordonedAnnotation] == "true" {
			return false, nil
		}
		return true, nil
	}
	nodeCopy := node.DeepCopy()
	nodeCopy.Spec.Unschedulable = true
	if nodeCopy.Annotations == nil {
		nodeCopy.Annotations = map[string]string{}
	}
	nodeCopy.Annotations[RollingCordonedAnnotation] = "true"
	if _, err := client.CoreV1().Nodes().Update(ctx, nodeCopy, metav1.UpdateOptions{}); err != nil {
		return false, fmt.Errorf("cordon node %s for rolling operation failed: %w", nodeName, err)
	}
	return false, nil
}

// UncordonNodeAfterRolling clears RollingCordonedAnnotation and uncordons nodeName
// when KubeOperator owns the cordon (wasPreCordoned == false).
func UncordonNodeAfterRolling(ctx context.Context, client kubernetes.Interface, nodeName string, wasPreCordoned bool) error {
	if wasPreCordoned {
		return nil
	}
	node, err := client.CoreV1().Nodes().Get(ctx, nodeName, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("get node %s failed: %w", nodeName, err)
	}
	nodeCopy := node.DeepCopy()
	changed := false
	if nodeCopy.Spec.Unschedulable {
		nodeCopy.Spec.Unschedulable = false
		changed = true
	}
	if nodeCopy.Annotations != nil {
		if _, ok := nodeCopy.Annotations[RollingCordonedAnnotation]; ok {
			delete(nodeCopy.Annotations, RollingCordonedAnnotation)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	if _, err := client.CoreV1().Nodes().Update(ctx, nodeCopy, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("uncordon node %s after rolling operation failed: %w", nodeName, err)
	}
	return nil
}

// DrainNode safely evicts workload pods from nodeName while honoring PodDisruptionBudgets.
func DrainNode(ctx context.Context, client kubernetes.Interface, nodeName string, opts DrainOptions) error {
	cfg := opts.withDefaults()

	pods, err := listEvictablePods(ctx, client, nodeName, cfg)
	if err != nil {
		return err
	}
	if len(pods) == 0 {
		cfg.logf("[drain] node %s has no evictable pods", nodeName)
		return nil
	}
	cfg.logf("[drain] evicting %d pods from node %s (timeout=%s)", len(pods), nodeName, cfg.Timeout)

	drainCtx, cancel := context.WithTimeout(ctx, cfg.Timeout)
	defer cancel()

	var grace *int64
	if cfg.GracePeriodSeconds > 0 {
		gp := cfg.GracePeriodSeconds
		grace = &gp
	}

	pending := make(map[string]corev1.Pod, len(pods))
	for _, p := range pods {
		pending[p.Namespace+"/"+p.Name] = p
	}

	return wait.PollUntilContextCancel(drainCtx, cfg.PollInterval, true, func(pollCtx context.Context) (bool, error) {
		for key, pod := range pending {
			live, err := client.CoreV1().Pods(pod.Namespace).Get(pollCtx, pod.Name, metav1.GetOptions{})
			if apierrors.IsNotFound(err) {
				delete(pending, key)
				continue
			}
			if err != nil {
				return false, fmt.Errorf("get pod %s failed: %w", key, err)
			}
			if live.UID != pod.UID || live.Spec.NodeName != nodeName ||
				live.Status.Phase == corev1.PodSucceeded || live.Status.Phase == corev1.PodFailed {
				delete(pending, key)
				continue
			}
			if live.DeletionTimestamp != nil {
				// Already terminating; wait for completion.
				continue
			}

			evictErr := EvictPod(pollCtx, client, live.Namespace, live.Name, grace)
			if evictErr == nil || apierrors.IsNotFound(evictErr) {
				cfg.logf("[drain] requested eviction of pod %s on node %s", key, nodeName)
				continue
			}
			if apierrors.IsTooManyRequests(evictErr) {
				cfg.logf("[drain] pod %s eviction blocked by PDB (429), will retry: %v", key, evictErr)
				continue
			}
			return false, fmt.Errorf("evict pod %s on node %s failed: %w", key, nodeName, evictErr)
		}

		if len(pending) == 0 {
			cfg.logf("[drain] node %s drained successfully", nodeName)
			return true, nil
		}
		cfg.logf("[drain] waiting for %d pod(s) to terminate on node %s", len(pending), nodeName)
		return false, nil
	})
}

func listEvictablePods(ctx context.Context, client kubernetes.Interface, nodeName string, cfg DrainOptions) ([]corev1.Pod, error) {
	selector := fields.OneTermEqualSelector("spec.nodeName", nodeName).String()
	podList, err := client.CoreV1().Pods(metav1.NamespaceAll).List(ctx, metav1.ListOptions{
		FieldSelector: selector,
	})
	if err != nil {
		return nil, fmt.Errorf("list pods on node %s failed: %w", nodeName, err)
	}

	var evictable []corev1.Pod
	var blockingErrors []string

	for _, pod := range podList.Items {
		// Always skip completed pods, kubelet mirror/static pods, and CSI FUSE mount pods (e.g. JuiceFS).
		if pod.Status.Phase == corev1.PodSucceeded || pod.Status.Phase == corev1.PodFailed {
			continue
		}
		if _, isMirror := pod.Annotations[MirrorPodAnnotationKey]; isMirror {
			continue
		}
		if isCSIMountPod(pod) {
			continue
		}

		// DaemonSet-owned pods
		if isDaemonSetPod(pod) {
			if cfg.IgnoreDaemonSets {
				continue
			}
			blockingErrors = append(blockingErrors, fmt.Sprintf("daemonset pod %s/%s (set ignoreDaemonSets=true to skip)", pod.Namespace, pod.Name))
			continue
		}

		// Local emptyDir check
		if hasEmptyDirVolume(pod) && !cfg.DeleteEmptyDirData {
			blockingErrors = append(blockingErrors, fmt.Sprintf("pod %s/%s uses emptyDir (set deleteEmptyDirData=true to evict)", pod.Namespace, pod.Name))
			continue
		}

		// Standalone unmanaged pods check
		if len(pod.OwnerReferences) == 0 && !cfg.Force {
			blockingErrors = append(blockingErrors, fmt.Sprintf("unmanaged standalone pod %s/%s (set forceDrain=true to evict)", pod.Namespace, pod.Name))
			continue
		}

		evictable = append(evictable, pod)
	}

	if len(blockingErrors) > 0 {
		return nil, fmt.Errorf("cannot safely drain node %s: %s", nodeName, strings.Join(blockingErrors, "; "))
	}
	return evictable, nil
}

func isDaemonSetPod(pod corev1.Pod) bool {
	for _, ref := range pod.OwnerReferences {
		if ref.Kind == "DaemonSet" {
			return true
		}
	}
	return false
}

// isCSIMountPod identifies standalone CSI FUSE mount pods (such as JuiceFS CSI mount pods)
// whose lifecycle is managed by the CSI driver based on consumer pods; evicting them directly
// breaks active mounts and stalls on CSI finalizers, whereas draining consumer pods lets CSI
// unmount and clean them up automatically.
func isCSIMountPod(pod corev1.Pod) bool {
	if pod.Labels == nil {
		return false
	}
	if pod.Labels["app.kubernetes.io/name"] == "juicefs-mount" {
		return true
	}
	if pod.Labels["app.kubernetes.io/component"] == "mount" && pod.Labels["app.kubernetes.io/managed-by"] != "" {
		return true
	}
	return false
}

func hasEmptyDirVolume(pod corev1.Pod) bool {
	for _, v := range pod.Spec.Volumes {
		if v.EmptyDir != nil {
			return true
		}
	}
	return false
}

// IsNodeReady returns true when the node's Ready condition is True.
func IsNodeReady(node corev1.Node) bool {
	for _, cond := range node.Status.Conditions {
		if cond.Type == corev1.NodeReady {
			return cond.Status == corev1.ConditionTrue
		}
	}
	return false
}

// WaitNodeReadyAndVersion waits until nodeName reports Ready=True and (if expectedVersion != "")
// its KubeletVersion matches expectedVersion (with or without leading "v").
func WaitNodeReadyAndVersion(ctx context.Context, client kubernetes.Interface, nodeName, expectedVersion string, timeout, interval time.Duration) error {
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	if interval <= 0 {
		interval = 5 * time.Second
	}
	wantVer := strings.TrimPrefix(strings.TrimSpace(expectedVersion), "v")

	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	return wait.PollUntilContextCancel(waitCtx, interval, true, func(pollCtx context.Context) (bool, error) {
		node, err := client.CoreV1().Nodes().Get(pollCtx, nodeName, metav1.GetOptions{})
		if err != nil {
			return false, nil
		}
		if !IsNodeReady(*node) {
			return false, nil
		}
		if wantVer != "" {
			gotVer := strings.TrimPrefix(strings.TrimSpace(node.Status.NodeInfo.KubeletVersion), "v")
			if !strings.HasPrefix(gotVer, wantVer) {
				return false, nil
			}
		}
		return true, nil
	})
}

// WaitNodeContainerRuntime waits until nodeName is Ready and reports the expected container runtime prefix
// (e.g. "containerd://").
func WaitNodeContainerRuntime(ctx context.Context, client kubernetes.Interface, nodeName, runtimePrefix string, timeout, interval time.Duration) error {
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	if interval <= 0 {
		interval = 5 * time.Second
	}
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	return wait.PollUntilContextCancel(waitCtx, interval, true, func(pollCtx context.Context) (bool, error) {
		node, err := client.CoreV1().Nodes().Get(pollCtx, nodeName, metav1.GetOptions{})
		if err != nil {
			return false, nil
		}
		if !IsNodeReady(*node) {
			return false, nil
		}
		if !strings.HasPrefix(strings.ToLower(node.Status.NodeInfo.ContainerRuntimeVersion), strings.ToLower(runtimePrefix)) {
			return false, nil
		}
		return true, nil
	})
}

// SetNodeCRISocketAnnotation updates kubeadm.alpha.kubernetes.io/cri-socket on a node
// so future kubeadm upgrade node invocations use the migrated CRI socket.
func SetNodeCRISocketAnnotation(ctx context.Context, client kubernetes.Interface, nodeName, criSocket string) error {
	node, err := client.CoreV1().Nodes().Get(ctx, nodeName, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("get node %s failed: %w", nodeName, err)
	}
	nodeCopy := node.DeepCopy()
	if nodeCopy.Annotations == nil {
		nodeCopy.Annotations = map[string]string{}
	}
	if nodeCopy.Annotations[KubeadmCRISocketAnnotation] == criSocket {
		return nil
	}
	nodeCopy.Annotations[KubeadmCRISocketAnnotation] = criSocket
	if _, err := client.CoreV1().Nodes().Update(ctx, nodeCopy, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("update node %s cri-socket annotation failed: %w", nodeName, err)
	}
	return nil
}
