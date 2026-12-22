package service

import (
	"context"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/KubeOperator/KubeOperator/pkg/constant"
	"github.com/KubeOperator/KubeOperator/pkg/db"
	"github.com/KubeOperator/KubeOperator/pkg/dto"
	"github.com/KubeOperator/KubeOperator/pkg/logger"
	"github.com/KubeOperator/KubeOperator/pkg/model"
	"github.com/KubeOperator/KubeOperator/pkg/repository"
	"github.com/KubeOperator/KubeOperator/pkg/service/cluster/adm/facts"
	"github.com/KubeOperator/KubeOperator/pkg/service/cluster/adm/phases"
	"github.com/KubeOperator/KubeOperator/pkg/util/ansible"
	clusterUtil "github.com/KubeOperator/KubeOperator/pkg/util/cluster"
	"github.com/KubeOperator/KubeOperator/pkg/util/kobe"
	"github.com/KubeOperator/KubeOperator/pkg/util/kotf"
	"github.com/KubeOperator/KubeOperator/pkg/util/ssh"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	kubeNodeListTimeout = 15 * time.Second
	hostTCPProbeTimeout = 4 * time.Second
	hostSSHProbeTimeout = 5 * time.Second
	maxHostProbeWorkers = 10
)

type ClusterNodeService interface {
	Get(clusterName, name string) (*dto.Node, error)
	List(clusterName string) ([]dto.Node, error)
	Batch(clusterName string, batch dto.NodeBatch) error
	Recreate(clusterName string, batch dto.NodeBatch) error
	Page(num, size int, isPolling, clusterName string) (*dto.NodePage, error)
	SyncMissing(clusterName string) (*dto.NodeSyncResult, error)
}

func NewClusterNodeService() ClusterNodeService {
	return &clusterNodeService{
		ClusterService: NewClusterService(),
		clusterRepo:    repository.NewClusterRepository(),
		NodeRepo:       repository.NewClusterNodeRepository(),
		taskLogService: NewTaskLogService(),
		HostRepo:       repository.NewHostRepository(),
		planService:    NewPlanService(),
		vmConfigRepo:   repository.NewVmConfigRepository(),
		ntpServerRepo:  repository.NewNtpServerRepository(),
		hostService:    NewHostService(),
		msgService:     NewMsgService(),
	}
}

type clusterNodeService struct {
	ClusterService ClusterService
	clusterRepo    repository.ClusterRepository
	NodeRepo       repository.ClusterNodeRepository
	taskLogService TaskLogService
	HostRepo       repository.HostRepository
	planService    PlanService
	vmConfigRepo   repository.VmConfigRepository
	ntpServerRepo  repository.NtpServerRepository
	hostService    HostService
	msgService     MsgService
}

func (c *clusterNodeService) Get(clusterName, name string) (*dto.Node, error) {
	var n model.ClusterNode
	cluster, err := c.ClusterService.Get(clusterName)
	if err != nil {
		return nil, err
	}

	err = db.DB.Where("cluster_id = ? AND name = ?", cluster.ID, name).Find(&n).Error
	if err != nil {
		return nil, err
	}
	return &dto.Node{
		ClusterNode: n,
	}, nil
}

func listKubeNodes(cluster *model.Cluster) (*v1.NodeList, error) {
	client, err := clusterUtil.NewClusterClient(cluster)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), kubeNodeListTimeout)
	defer cancel()
	return client.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
}

func listLiveKubeNodeNames(cluster *model.Cluster) (map[string]struct{}, error) {
	kubeNodes, err := listKubeNodes(cluster)
	if err != nil {
		return nil, err
	}
	result := make(map[string]struct{}, len(kubeNodes.Items))
	for _, kn := range kubeNodes.Items {
		result[kn.ObjectMeta.Name] = struct{}{}
	}
	return result, nil
}

func (c clusterNodeService) Page(num, size int, isPolling, clusterName string) (*dto.NodePage, error) {
	count, mNodes, err := c.NodeRepo.Page(num, size, clusterName)
	if err != nil {
		return nil, err
	}

	cluster, err := c.clusterRepo.GetWithPreload(clusterName, []string{"SpecConf", "Secret", "Nodes", "Nodes.Host", "Nodes.Host.Credential"})
	if err != nil {
		return nil, err
	}
	kubeNodes, err := listKubeNodes(&cluster)
	if err != nil {
		return nil, err
	}
	nodesAfterSync, runningList, notReadyList, lostedList := reconcileNodeStatus(mNodes, kubeNodes, cluster.Source, isPolling)
	missingNodes, allLostIDs := findMissingClusterNodes(cluster.Nodes, kubeNodes)
	lostedList = append(lostedList, allLostIDs...)
	persistNodeStatusUpdates(runningList, nil, notReadyList, lostedList)

	missingNames := make([]string, 0, len(missingNodes))
	for _, mn := range missingNodes {
		missingNames = append(missingNames, mn.Name)
	}
	sort.Strings(missingNames)

	return &dto.NodePage{
		Items:        nodesAfterSync,
		Total:        count,
		MissingNodes: missingNames,
	}, nil
}

func (c clusterNodeService) List(clusterName string) ([]dto.Node, error) {
	mNodes, err := c.NodeRepo.List(clusterName)
	if err != nil {
		return nil, err
	}
	cluster, err := c.clusterRepo.GetWithPreload(clusterName, []string{"SpecConf", "Secret", "Nodes", "Nodes.Host", "Nodes.Host.Credential"})
	if err != nil {
		return nil, err
	}
	kubeNodes, err := listKubeNodes(&cluster)
	if err != nil {
		return nil, err
	}
	nodesAfterSync, runningList, notReadyList, lostedList := reconcileNodeStatus(mNodes, kubeNodes, cluster.Source, "true")
	persistNodeStatusUpdates(runningList, nil, notReadyList, lostedList)
	return nodesAfterSync, nil
}

func (c *clusterNodeService) SyncMissing(clusterName string) (*dto.NodeSyncResult, error) {
	cluster, err := c.clusterRepo.GetWithPreload(clusterName, []string{"SpecConf", "SpecNetwork", "SpecRuntime", "Plan", "Secret", "Nodes", "Nodes.Host", "Nodes.Host.Credential", "Nodes.Host.Zone"})
	if err != nil {
		return nil, fmt.Errorf("can not found %s", clusterName)
	}
	var currentNodes []model.ClusterNode
	if err := db.DB.Where("cluster_id = ?", cluster.ID).Preload("Host").Preload("Host.Credential").Preload("Host.Zone").Find(&currentNodes).Error; err != nil {
		return nil, fmt.Errorf("can not read cluster %s current nodes %s", cluster.Name, err.Error())
	}
	for _, node := range currentNodes {
		if isTransientNodeStatus(node.Status) {
			return nil, errors.New("NODE_ALREADY_RUNNING_TASK")
		}
	}
	if c.taskLogService.IsTaskOn(clusterName) {
		return nil, errors.New("TASK_IN_EXECUTION")
	}

	kubeNodes, err := listKubeNodes(&cluster)
	if err != nil {
		return nil, errors.New("CLUSTER_API_UNAVAILABLE")
	}
	missingNodes, _ := findMissingClusterNodes(currentNodes, kubeNodes)
	if len(missingNodes) == 0 {
		return &dto.NodeSyncResult{
			RemovedNodes: []string{},
			SkippedNodes: []string{},
		}, nil
	}

	if err := cleanupNodesMetadata(&cluster, missingNodes); err != nil {
		return nil, err
	}
	removedNames := make([]string, 0, len(missingNodes))
	for _, n := range missingNodes {
		removedNames = append(removedNames, n.Name)
	}
	sort.Strings(removedNames)
	logger.Log.Infof("synced cluster %s missing nodes, cleaned %d stale records: %v", cluster.Name, len(removedNames), removedNames)
	return &dto.NodeSyncResult{
		RemovedNodes: removedNames,
		SkippedNodes: []string{},
	}, nil
}

func (c *clusterNodeService) Batch(clusterName string, item dto.NodeBatch) error {
	cluster, err := c.clusterRepo.GetWithPreload(clusterName, []string{"SpecConf", "SpecNetwork", "SpecRuntime", "Plan", "Secret", "Nodes", "Nodes.Host", "Nodes.Host.Credential", "Nodes.Host.Zone", "MultiClusterRepositories"})
	if err != nil {
		return fmt.Errorf("can not found %s", clusterName)
	}
	var currentNodes []model.ClusterNode
	if err := db.DB.Where("cluster_id = ?", cluster.ID).Preload("Host").Preload("Host.Credential").Preload("Host.Zone").Find(&currentNodes).Error; err != nil {
		return fmt.Errorf("can not read cluster %s current nodes %s", cluster.Name, err.Error())
	}
	for _, node := range currentNodes {
		if node.Status == constant.StatusCreating || node.Status == constant.StatusInitializing || node.Status == constant.StatusWaiting {
			return errors.New("NODE_ALREADY_RUNNING_TASK")
		}
	}
	isON := c.taskLogService.IsTaskOn(clusterName)
	if isON {
		return errors.New("TASK_IN_EXECUTION")
	}
	switch item.Operation {
	case constant.BatchOperationCreate:
		return c.batchCreate(&cluster, currentNodes, item)
	case constant.BatchOperationDelete:
		if len(item.Nodes) == 0 {
			return errors.New("NODE_NOT_FOUND")
		}
		var nodesForDelete []model.ClusterNode
		if err := db.DB.Where("cluster_id = ? AND name in (?)", cluster.ID, item.Nodes).
			Preload("Host").
			Preload("Host.Credential").
			Preload("Host.Zone").
			Find(&nodesForDelete).Error; err != nil {
			return err
		}
		if len(nodesForDelete) == 0 {
			return errors.New("NODE_NOT_FOUND")
		}

		liveNodes, liveErr := listLiveKubeNodeNames(&cluster)
		liveCheckOK := liveErr == nil && len(liveNodes) > 0
		if liveErr != nil {
			logger.Log.Warnf("list live k8s nodes for cluster %s failed before delete: %v", cluster.Name, liveErr)
		}

		if err := validateDeleteNodes(&cluster, currentNodes, nodesForDelete, liveNodes, liveCheckOK, item.IsForce); err != nil {
			return err
		}

		if cluster.Source == constant.ClusterSourceExternal {
			if err := cleanupNodesMetadata(&cluster, nodesForDelete); err != nil {
				return err
			}
			logger.Log.Infof("cleaned %d external cluster %s node metadata records", len(nodesForDelete), cluster.Name)
			return nil
		}

		tasklog, err := c.taskLogService.NewTerminalTask(cluster.ID, constant.TaskLogTypeClusterNodeShrink)
		if err != nil {
			return err
		}
		nodeIDs := make([]string, 0, len(nodesForDelete))
		for _, n := range nodesForDelete {
			nodeIDs = append(nodeIDs, n.ID)
		}
		if err := db.DB.Model(&model.ClusterNode{}).Where("cluster_id = ? AND id in (?)", cluster.ID, nodeIDs).
			Updates(map[string]interface{}{
				"Status":        constant.StatusTerminating,
				"Message":       "",
				"CurrentTaskID": tasklog.ID,
			}).Error; err != nil {
			logger.Log.Errorf("can not update node status %s", err.Error())
			_ = c.taskLogService.End(tasklog, false, err.Error())
			return err
		}
		cluster.TaskLog = *tasklog
		cluster.CurrentTaskID = tasklog.ID
		_ = c.clusterRepo.Save(&cluster)

		go c.removeNodes(&cluster, item, currentNodes, nodesForDelete, liveNodes, liveCheckOK)
		return nil
	}
	return nil
}

func validateDeleteNodes(cluster *model.Cluster, currentNodes, nodesForDelete []model.ClusterNode, liveNodes map[string]struct{}, liveCheckOK bool, isForce bool) error {
	if cluster.Source == constant.ClusterSourceExternal {
		if !liveCheckOK && !isForce {
			return errors.New("CLUSTER_API_UNAVAILABLE")
		}
		if liveCheckOK && !isForce {
			for _, node := range nodesForDelete {
				if _, exists := liveNodes[node.Name]; exists {
					return errors.New("EXTERNAL_NODE_STILL_IN_CLUSTER")
				}
			}
		}
	}

	deleteSet := make(map[string]struct{}, len(nodesForDelete))
	for _, n := range nodesForDelete {
		deleteSet[n.Name] = struct{}{}
	}
	remainingMasters := 0
	for _, n := range currentNodes {
		if n.Role == constant.NodeRoleNameMaster {
			if _, deleting := deleteSet[n.Name]; !deleting {
				remainingMasters++
			}
		}
	}
	for _, node := range nodesForDelete {
		if node.Role != constant.NodeRoleNameMaster {
			continue
		}
		if remainingMasters == 0 {
			return errors.New("LAST_MASTER_CAN_NOT_DELETE")
		}
		if liveCheckOK {
			if _, exists := liveNodes[node.Name]; exists {
				return errors.New("MASTER_NODE_CAN_NOT_DELETE")
			}
		} else if !(node.Status == constant.StatusLost && isForce) {
			return errors.New("MASTER_NODE_CAN_NOT_DELETE")
		}
	}
	return nil
}

type HostProbeResult struct {
	Reachable        bool
	HasKubeArtifacts bool
	Err              error
}

type NodeRemovalPlan struct {
	RemoveFromK8s   []model.ClusterNode
	ResetHosts      []model.ClusterNode
	UnreachableLive []model.ClusterNode
	Notes           []string
}

func planNodeRemoval(
	cluster *model.Cluster,
	nodesForDelete []model.ClusterNode,
	liveNodes map[string]struct{},
	liveCheckOK bool,
	isForce bool,
	probes map[string]HostProbeResult,
) NodeRemovalPlan {
	var plan NodeRemovalPlan
	for _, node := range nodesForDelete {
		inK8s := true
		if liveCheckOK {
			_, inK8s = liveNodes[node.Name]
		}
		if inK8s {
			plan.RemoveFromK8s = append(plan.RemoveFromK8s, node)
		} else {
			plan.Notes = append(plan.Notes, fmt.Sprintf("[INFO] Node %s is already absent from Kubernetes cluster; skipping K8s drain/delete playbook.", node.Name))
		}

		if cluster.Provider == constant.ClusterProviderPlan || cluster.Source == constant.ClusterSourceExternal {
			continue
		}
		if node.Host.ID == "" || node.Host.Ip == "" {
			plan.Notes = append(plan.Notes, fmt.Sprintf("[INFO] Node %s has no bound host record; skipping host reset playbook.", node.Name))
			continue
		}
		if !inK8s && node.Role == constant.NodeRoleNameMaster {
			plan.Notes = append(plan.Notes, fmt.Sprintf("[INFO] Master node %s (%s) is already absent from Kubernetes cluster; skipping worker reset playbook and cleaning platform metadata only.", node.Name, node.Host.Ip))
			continue
		}
		if !inK8s && isForce {
			plan.Notes = append(plan.Notes, fmt.Sprintf("[INFO] Node %s (%s) is already absent from Kubernetes cluster and force delete is enabled; skipping host reset playbook.", node.Name, node.Host.Ip))
			continue
		}

		probe, ok := probes[node.Name]
		if !ok {
			plan.ResetHosts = append(plan.ResetHosts, node)
			continue
		}
		if !probe.Reachable {
			if !inK8s {
				plan.Notes = append(plan.Notes, fmt.Sprintf("[INFO] Node %s (%s) is already absent from Kubernetes cluster and host is unreachable (%v); skipping host reset playbook and cleaning platform metadata.", node.Name, node.Host.Ip, probe.Err))
			} else if isForce {
				plan.Notes = append(plan.Notes, fmt.Sprintf("[WARN] Node %s (%s) host is unreachable (%v) and force delete is enabled; skipping host reset playbook.", node.Name, node.Host.Ip, probe.Err))
			} else {
				plan.UnreachableLive = append(plan.UnreachableLive, node)
				plan.Notes = append(plan.Notes, fmt.Sprintf("[ERROR] Node %s (%s) host is unreachable (%v); cannot run reset playbook without force delete.", node.Name, node.Host.Ip, probe.Err))
			}
			continue
		}
		if !inK8s && !probe.HasKubeArtifacts {
			plan.Notes = append(plan.Notes, fmt.Sprintf("[INFO] Node %s (%s) is already absent from Kubernetes cluster and no kubelet config found on host; skipping reset playbook and cleaning platform metadata.", node.Name, node.Host.Ip))
			continue
		}
		plan.ResetHosts = append(plan.ResetHosts, node)
	}
	return plan
}

func probeNodeHostsConcurrently(
	cluster *model.Cluster,
	nodesForDelete []model.ClusterNode,
	liveNodes map[string]struct{},
	liveCheckOK bool,
	isForce bool,
) map[string]HostProbeResult {
	results := make(map[string]HostProbeResult)
	if cluster.Provider == constant.ClusterProviderPlan || cluster.Source == constant.ClusterSourceExternal {
		return results
	}

	type probeTarget struct {
		node  model.ClusterNode
		inK8s bool
	}
	var targets []probeTarget
	for _, node := range nodesForDelete {
		if node.Host.ID == "" || node.Host.Ip == "" {
			continue
		}
		inK8s := true
		if liveCheckOK {
			_, inK8s = liveNodes[node.Name]
		}
		if !inK8s && (node.Role == constant.NodeRoleNameMaster || isForce) {
			continue
		}
		targets = append(targets, probeTarget{node: node, inK8s: inK8s})
	}
	if len(targets) == 0 {
		return results
	}

	var (
		mu sync.Mutex
		wg sync.WaitGroup
	)
	sem := make(chan struct{}, maxHostProbeWorkers)
	for _, t := range targets {
		t := t
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			res := probeSingleNodeHost(t.node, !t.inK8s)
			mu.Lock()
			results[t.node.Name] = res
			mu.Unlock()
		}()
	}
	wg.Wait()
	return results
}

func probeSingleNodeHost(node model.ClusterNode, checkKubeArtifacts bool) HostProbeResult {
	port := node.Host.Port
	if port == 0 {
		port = 22
	}
	addr := net.JoinHostPort(node.Host.Ip, strconv.Itoa(port))
	conn, err := net.DialTimeout("tcp", addr, hostTCPProbeTimeout)
	if err != nil {
		return HostProbeResult{Reachable: false, Err: err}
	}
	_ = conn.Close()

	sshCfg := node.ToSSHConfig()
	sshCfg.Port = port
	sshCfg.DialTimeOut = hostSSHProbeTimeout
	sshCfg.Retry = 0
	sshClient, err := ssh.New(&sshCfg)
	if err != nil {
		return HostProbeResult{Reachable: false, Err: err}
	}
	if !checkKubeArtifacts {
		if err := sshClient.Ping(); err != nil {
			return HostProbeResult{Reachable: false, Err: err}
		}
		return HostProbeResult{Reachable: true, HasKubeArtifacts: true}
	}

	stdout, _, _, err := sshClient.Exec("test -e /etc/kubernetes/kubelet.conf -o -e /etc/kubernetes/bootstrap-kubelet.conf -o -e /var/lib/kubelet/config.yaml && echo PRESENT || echo ABSENT")
	if err != nil {
		return HostProbeResult{Reachable: false, Err: err}
	}
	hasArtifacts := !strings.Contains(stdout, "ABSENT")
	return HostProbeResult{Reachable: true, HasKubeArtifacts: hasArtifacts}
}

func appendTaskLog(clusterName, taskID string, lines ...string) {
	if len(lines) == 0 || clusterName == "" || taskID == "" {
		return
	}
	writer, err := ansible.CreateAnsibleLogWriterWithId(clusterName, taskID)
	if err != nil {
		logger.Log.Errorf("open task log writer failed: %v", err)
		return
	}
	defer writer.Close()
	for _, line := range lines {
		_, _ = fmt.Fprintln(writer, line)
	}
}

func (c *clusterNodeService) removeNodes(
	cluster *model.Cluster,
	item dto.NodeBatch,
	currentNodes, nodesForDelete []model.ClusterNode,
	liveNodes map[string]struct{},
	liveCheckOK bool,
) {
	nodeIDs := make([]string, 0, len(nodesForDelete))
	for _, node := range nodesForDelete {
		nodeIDs = append(nodeIDs, node.ID)
	}

	probes := probeNodeHostsConcurrently(cluster, nodesForDelete, liveNodes, liveCheckOK, item.IsForce)
	plan := planNodeRemoval(cluster, nodesForDelete, liveNodes, liveCheckOK, item.IsForce, probes)
	for _, note := range plan.Notes {
		logger.Log.Info(note)
	}
	appendTaskLog(cluster.Name, cluster.TaskLog.ID, plan.Notes...)

	if cluster.Provider == constant.ClusterProviderPlan {
		var p model.Plan
		if err := db.DB.Where("id = ?", cluster.PlanID).First(&p).Error; err != nil {
			c.updateNodeStatus(cluster, constant.ClusterRemoveWorker, constant.StatusFailed, nodeIDs, err)
			return
		}
		planDTO, err := c.planService.Get(p.Name)
		if err != nil {
			c.updateNodeStatus(cluster, constant.ClusterRemoveWorker, constant.StatusFailed, nodeIDs, err)
			return
		}
		cluster.Plan = planDTO.Plan

		if len(plan.RemoveFromK8s) > 0 {
			logger.Log.Info("start run removeWorkerPlaybook")
			if err := c.runDeleteWorkerPlaybook(cluster, plan.RemoveFromK8s, removeWorkerPlaybook); err != nil {
				if !item.IsForce {
					c.updateNodeStatus(cluster, constant.ClusterRemoveWorker, constant.StatusFailed, nodeIDs, err)
					return
				}
				logger.Log.Errorf("run removeWorkerPlaybook failed, err: %s", err.Error())
			}
		}
		if err := c.destroyHosts(cluster, currentNodes, nodeIDs); err != nil {
			if !item.IsForce {
				c.updateNodeStatus(cluster, constant.ClusterRemoveWorker, constant.StatusFailed, nodeIDs, err)
				return
			}
			logger.Log.Errorf("destroy host failed, err: %s", err.Error())
		}
	} else {
		if len(plan.RemoveFromK8s) > 0 {
			logger.Log.Info("start run removeWorkerPlaybook")
			if err := c.runDeleteWorkerPlaybook(cluster, plan.RemoveFromK8s, removeWorkerPlaybook); err != nil {
				if !item.IsForce {
					c.updateNodeStatus(cluster, constant.ClusterRemoveWorker, constant.StatusFailed, nodeIDs, err)
					return
				}
				logger.Log.Errorf("run removeWorkerPlaybook failed, err: %s", err.Error())
			}
		}
		if len(plan.UnreachableLive) > 0 && !item.IsForce {
			var hosts []string
			for _, n := range plan.UnreachableLive {
				hosts = append(hosts, fmt.Sprintf("%s(%s)", n.Name, n.Host.Ip))
			}
			err := fmt.Errorf("host unreachable for node(s) %s; check host SSH connectivity or enable force delete", strings.Join(hosts, ", "))
			c.updateNodeStatus(cluster, constant.ClusterRemoveWorker, constant.StatusFailed, nodeIDs, err)
			return
		}
		if len(plan.ResetHosts) > 0 {
			logger.Log.Info("start run resetWorkerPlaybook")
			if err := c.runDeleteWorkerPlaybook(cluster, plan.ResetHosts, resetWorkerPlaybook); err != nil {
				if !item.IsForce {
					c.updateNodeStatus(cluster, constant.ClusterRemoveWorker, constant.StatusFailed, nodeIDs, err)
					return
				}
				logger.Log.Errorf("run resetWorkerPlaybook failed, err: %s", err.Error())
			}
		}
	}

	logger.Log.Info("delete all nodes successful! now start update cluster datas")
	if err := cleanupNodesMetadata(cluster, nodesForDelete); err != nil {
		c.updateNodeStatus(cluster, constant.ClusterRemoveWorker, constant.StatusFailed, nodeIDs, err)
		return
	}
	appendTaskLog(cluster.Name, cluster.TaskLog.ID, "[INFO] Cleaned platform node metadata and released host bindings successfully.")
	cluster.CurrentTaskID = ""
	_ = c.clusterRepo.Save(cluster)
	c.updateNodeStatus(cluster, constant.ClusterRemoveWorker, constant.StatusRunning, nodeIDs, nil)
	logger.Log.Info("delete node successful!")
}

func cleanupNodesMetadata(cluster *model.Cluster, nodes []model.ClusterNode) error {
	if len(nodes) == 0 {
		return nil
	}
	nodeIDs := make([]string, 0, len(nodes))
	hostIDSet := make(map[string]struct{}, len(nodes))
	hostIPSet := make(map[string]struct{}, len(nodes))
	var (
		hostIDs []string
		hostIPs []string
	)
	for _, node := range nodes {
		nodeIDs = append(nodeIDs, node.ID)
		hid := node.Host.ID
		if hid == "" {
			hid = node.HostID
		}
		if hid != "" {
			if _, ok := hostIDSet[hid]; !ok {
				hostIDSet[hid] = struct{}{}
				hostIDs = append(hostIDs, hid)
			}
		}
		if node.Host.Ip != "" {
			if _, ok := hostIPSet[node.Host.Ip]; !ok {
				hostIPSet[node.Host.Ip] = struct{}{}
				hostIPs = append(hostIPs, node.Host.Ip)
			}
		}
	}

	tx := db.DB.Begin()
	if cluster.Source != constant.ClusterSourceExternal {
		if cluster.Provider == constant.ClusterProviderPlan {
			if len(hostIDs) > 0 {
				if err := tx.Where("id in (?)", hostIDs).Delete(&model.Host{}).Error; err != nil {
					tx.Rollback()
					return err
				}
				if err := tx.Where("resource_id in (?) AND resource_type = ?", hostIDs, constant.ResourceHost).
					Delete(&model.ProjectResource{}).Error; err != nil {
					tx.Rollback()
					return err
				}
				if err := tx.Where("resource_id in (?) AND resource_type = ?", hostIDs, constant.ResourceHost).
					Delete(&model.ClusterResource{}).Error; err != nil {
					tx.Rollback()
					return err
				}
			}
			if len(hostIPs) > 0 {
				if err := tx.Model(&model.Ip{}).Where("address in (?)", hostIPs).
					Update("status", constant.IpAvailable).Error; err != nil {
					tx.Rollback()
					return err
				}
			}
		} else if len(hostIDs) > 0 {
			if err := tx.Model(&model.Host{}).Where("id in (?)", hostIDs).
				Update(map[string]interface{}{"ClusterID": ""}).Error; err != nil {
				tx.Rollback()
				return err
			}
			if err := tx.Where("resource_id in (?) AND resource_type = ?", hostIDs, constant.ResourceHost).
				Delete(&model.ClusterResource{}).Error; err != nil {
				tx.Rollback()
				return err
			}
		}
	}
	if err := tx.Where("cluster_id = ? AND id in (?)", cluster.ID, nodeIDs).Delete(&model.ClusterNode{}).Error; err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit().Error
}

func (c *clusterNodeService) destroyHosts(cluster *model.Cluster, currentNodes []model.ClusterNode, deleteNodeIDs []string) error {
	var aliveHosts []*model.Host
	for i := range currentNodes {
		alive := true
		for k := range deleteNodeIDs {
			if currentNodes[i].ID == deleteNodeIDs[k] {
				alive = false
			}
		}
		if alive {
			aliveHosts = append(aliveHosts, &currentNodes[i].Host)
		}
	}
	k := kotf.NewTerraform(&kotf.Config{Cluster: cluster.Name})
	return doInit(k, cluster.Plan, aliveHosts)
}

const removeWorkerPlaybook = "96-remove-worker.yml"
const resetWorkerPlaybook = "97-reset-worker.yml"

func (c *clusterNodeService) runDeleteWorkerPlaybook(cluster *model.Cluster, nodes []model.ClusterNode, playbookName string) error {
	writer, err := ansible.CreateAnsibleLogWriterWithId(cluster.Name, cluster.TaskLog.ID)
	if err != nil {
		logger.Log.Error(err)
	} else {
		defer writer.Close()
	}
	cluster.Nodes, _ = c.NodeRepo.List(cluster.Name)
	inventory := cluster.ParseInventoryWithoutProbe()

	existingHosts := make(map[string]struct{}, len(inventory.Hosts))
	for _, h := range inventory.Hosts {
		existingHosts[h.Name] = struct{}{}
	}
	for _, n := range nodes {
		hostName := n.Name
		if cluster.NodeNameRule == constant.NodeNameRuleIP && n.Host.Ip != "" {
			hostName = n.Host.Ip
		}
		if _, ok := existingHosts[hostName]; !ok {
			inventory.Hosts = append(inventory.Hosts, n.ToKobeHostWithoutProbe(cluster.NodeNameRule, constant.LbModeInternal))
			existingHosts[hostName] = struct{}{}
		}
	}

	for i := range inventory.Groups {
		if inventory.Groups[i].Name == "del-worker" {
			for _, n := range nodes {
				inventory.Groups[i].Hosts = append(inventory.Groups[i].Hosts, n.Name)
			}
		}
		if inventory.Groups[i].Name == "kube-master" && len(inventory.Groups[i].Hosts) == 0 {
			for _, cn := range cluster.Nodes {
				if cn.Role == constant.NodeRoleNameMaster && cn.Status != constant.StatusLost {
					inventory.Groups[i].Hosts = append(inventory.Groups[i].Hosts, cn.Name)
				}
			}
		}
	}
	k := kobe.NewAnsible(&kobe.Config{
		Inventory: inventory,
	})
	for i := range facts.DefaultFacts {
		k.SetVar(i, facts.DefaultFacts[i])
	}
	clusterVars := cluster.GetKobeVars()
	for j, v := range clusterVars {
		k.SetVar(j, v)
	}
	k.SetVar(facts.ClusterNameFactName, cluster.Name)
	ntps, _ := c.ntpServerRepo.GetAddressStr()
	k.SetVar(facts.NtpServerFactName, ntps)
	if err = phases.RunPlaybookAndGetResult(k, playbookName, "", writer); err != nil {
		return err
	}
	return nil
}

func (c *clusterNodeService) Recreate(clusterName string, batch dto.NodeBatch) error {
	cluster, err := c.clusterRepo.GetWithPreload(clusterName, []string{"SpecConf", "SpecNetwork", "SpecRuntime", "Secret", "Nodes", "Nodes.Host", "Nodes.Host.Credential"})
	if err != nil {
		return err
	}
	tasklog, err := c.taskLogService.GetByID(cluster.CurrentTaskID)
	if err != nil {
		return err
	}
	cluster.TaskLog = tasklog
	if err := c.taskLogService.RestartTask(&cluster, constant.TaskLogTypeClusterNodeExtend); err != nil {
		return err
	}

	var nodes []model.ClusterNode
	if err := db.DB.Where("cluster_id = ? AND current_task_id = ?", cluster.ID, cluster.CurrentTaskID).Find(&nodes).Error; err != nil {
		return err
	}
	taskIDForUpdate := batch.StatusID
	if taskIDForUpdate == "" {
		taskIDForUpdate = cluster.CurrentTaskID
	}
	if err := db.DB.Model(&model.ClusterNode{}).Where("cluster_id = ? AND current_task_id = ?", cluster.ID, taskIDForUpdate).
		Updates(map[string]interface{}{"Status": constant.StatusInitializing}).Error; err != nil {
		return fmt.Errorf("can not update cluster status %s", err.Error())
	}

	writer, err := ansible.CreateAnsibleLogWriterWithId(cluster.Name, cluster.TaskLog.ID)
	if err != nil {
		return err
	}

	logger.Log.WithFields(logrus.Fields{
		"log_id": cluster.TaskLog.ID,
	}).Debugf("get ansible writer log of cluster %s successful, now start to init the cluster", cluster.Name)

	go c.addWorkInit(&cluster, nodes, writer, "recreate")
	return nil
}

func isTransientNodeStatus(status string) bool {
	switch status {
	case constant.StatusCreating, constant.StatusInitializing, constant.StatusWaiting, constant.StatusTerminating:
		return true
	default:
		return false
	}
}

func findMissingClusterNodes(allNodes []model.ClusterNode, kubeNodes *v1.NodeList) ([]model.ClusterNode, []string) {
	if kubeNodes == nil || len(kubeNodes.Items) == 0 || len(allNodes) == 0 {
		return nil, nil
	}
	kubeNodeSet := make(map[string]struct{}, len(kubeNodes.Items))
	for _, kn := range kubeNodes.Items {
		kubeNodeSet[kn.ObjectMeta.Name] = struct{}{}
	}

	matchedCount := 0
	liveMasterCount := 0
	for _, node := range allNodes {
		if _, ok := kubeNodeSet[node.Name]; ok {
			matchedCount++
			if node.Role == constant.NodeRoleNameMaster {
				liveMasterCount++
			}
		}
	}
	// Safety guard: never treat all DB nodes as missing if none match live K8s nodes.
	if matchedCount == 0 {
		return nil, nil
	}

	var (
		missing []model.ClusterNode
		lostIDs []string
	)
	for _, node := range allNodes {
		if _, ok := kubeNodeSet[node.Name]; ok {
			continue
		}
		if isTransientNodeStatus(node.Status) {
			continue
		}
		if node.Role == constant.NodeRoleNameMaster && liveMasterCount == 0 {
			continue
		}
		missing = append(missing, node)
		if node.Status == constant.StatusRunning || node.Status == constant.StatusNotReady {
			lostIDs = append(lostIDs, node.ID)
		}
	}
	return missing, lostIDs
}

// db 存在，cluster 不存在  ====>  失联
func reconcileNodeStatus(nodesInDB []model.ClusterNode, kubeNodes *v1.NodeList, source, isPolling string) ([]dto.Node, []string, []string, []string) {
	var (
		runningList  []string
		notReadyList []string
		lostedList   []string
		nodes        = make([]dto.Node, 0, len(nodesInDB))
	)
	hasLiveNodes := kubeNodes != nil && len(kubeNodes.Items) > 0
	kubeNodeMap := make(map[string]v1.Node)
	if hasLiveNodes {
		for _, kn := range kubeNodes.Items {
			kubeNodeMap[kn.ObjectMeta.Name] = kn
		}
	}

	for _, node := range nodesInDB {
		n := dto.Node{
			ClusterNode: node,
			Ip:          node.Host.Ip,
		}
		if kn, ok := kubeNodeMap[node.Name]; ok {
			if source == constant.ClusterSourceExternal {
				for _, addr := range kn.Status.Addresses {
					if addr.Type == "InternalIP" {
						n.Ip = addr.Address
						break
					}
				}
			}
			n.Info = kn
			if isPolling != "true" {
				if node.Status == constant.StatusRunning || node.Status == constant.StatusNotReady || node.Status == constant.StatusLost {
					for _, condition := range kn.Status.Conditions {
						if condition.Type == "Ready" && condition.Status == "True" {
							if node.Status != constant.StatusRunning {
								runningList = append(runningList, node.ID)
							}
							n.Status = constant.StatusRunning
						}
						if condition.Type == "Ready" && (condition.Status == "False" || condition.Status == "Unknown") {
							if node.Status != constant.StatusNotReady {
								notReadyList = append(notReadyList, node.ID)
							}
							n.Status = constant.StatusNotReady
							n.Message = condition.Message
						}
					}
				}
			}
			nodes = append(nodes, n)
			continue
		}

		if hasLiveNodes && !isTransientNodeStatus(node.Status) {
			n.MissingInK8s = true
			if node.Status == constant.StatusRunning || node.Status == constant.StatusNotReady {
				n.Status = constant.StatusLost
				lostedList = append(lostedList, node.ID)
			}
		}
		nodes = append(nodes, n)
	}
	return nodes, runningList, notReadyList, lostedList
}

func dedupeStrings(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(items))
	out := make([]string, 0, len(items))
	for _, s := range items {
		if s == "" {
			continue
		}
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	return out
}

func persistNodeStatusUpdates(runningList, failedList, notReadyList, lostedList []string) {
	if db.DB == nil {
		return
	}
	runningList = dedupeStrings(runningList)
	failedList = dedupeStrings(failedList)
	notReadyList = dedupeStrings(notReadyList)
	lostedList = dedupeStrings(lostedList)
	if len(runningList) == 0 && len(failedList) == 0 && len(notReadyList) == 0 && len(lostedList) == 0 {
		return
	}
	go func() {
		if len(runningList) != 0 {
			if err := db.DB.Model(&model.ClusterNode{}).Where("id in (?)", runningList).Updates(map[string]interface{}{"status": constant.StatusRunning}).Error; err != nil {
				logger.Log.Errorf("Change node(%v) status into running failed, err is %s", runningList, err.Error())
			}
		}
		if len(failedList) != 0 {
			if err := db.DB.Model(&model.ClusterNode{}).Where("id in (?)", failedList).Updates(map[string]interface{}{"status": constant.StatusFailed}).Error; err != nil {
				logger.Log.Errorf("Change node(%v) status into failed failed, err is %s", failedList, err.Error())
			}
		}
		if len(notReadyList) != 0 {
			if err := db.DB.Model(&model.ClusterNode{}).Where("id in (?)", notReadyList).Updates(map[string]interface{}{"status": constant.StatusNotReady}).Error; err != nil {
				logger.Log.Errorf("Change node(%v) status into not ready failed, err is %s", notReadyList, err.Error())
			}
		}
		if len(lostedList) != 0 {
			if err := db.DB.Model(&model.ClusterNode{}).Where("id in (?)", lostedList).Updates(map[string]interface{}{"status": constant.StatusLost}).Error; err != nil {
				logger.Log.Errorf("Change node(%v) status into losted failed, err is %s", lostedList, err.Error())
			}
		}
	}()
}

// syncNodeStatus preserves compatibility with existing callers/tests.
func syncNodeStatus(nodesInDB []model.ClusterNode, kubeNodes *v1.NodeList, source, isPolling string) []dto.Node {
	nodes, runningList, notReadyList, lostedList := reconcileNodeStatus(nodesInDB, kubeNodes, source, isPolling)
	persistNodeStatusUpdates(runningList, nil, notReadyList, lostedList)
	return nodes
}
