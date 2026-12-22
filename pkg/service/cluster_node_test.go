package service

import (
	"errors"
	"testing"

	"github.com/KubeOperator/KubeOperator/pkg/constant"
	"github.com/KubeOperator/KubeOperator/pkg/model"
	"github.com/KubeOperator/KubeOperator/pkg/util/encrypt"
	"github.com/spf13/viper"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func makeKubeNode(name string, ready v1.ConditionStatus, ip string) v1.Node {
	return v1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Status: v1.NodeStatus{
			Addresses: []v1.NodeAddress{{Type: v1.NodeInternalIP, Address: ip}},
			Conditions: []v1.NodeCondition{
				{Type: v1.NodeReady, Status: ready},
			},
		},
	}
}

func TestReconcileNodeStatus(t *testing.T) {
	dbNodes := []model.ClusterNode{
		{ID: "1", Name: "m1", Role: constant.NodeRoleNameMaster, Status: constant.StatusRunning, Host: model.Host{Ip: "10.0.0.1"}},
		{ID: "2", Name: "w-gone-running", Role: constant.NodeRoleNameWorker, Status: constant.StatusRunning, Host: model.Host{Ip: "10.0.0.2"}},
		{ID: "3", Name: "w-gone-notready", Role: constant.NodeRoleNameWorker, Status: constant.StatusNotReady, Host: model.Host{Ip: "10.0.0.3"}},
		{ID: "4", Name: "w-gone-failed", Role: constant.NodeRoleNameWorker, Status: constant.StatusFailed, Host: model.Host{Ip: "10.0.0.4"}},
		{ID: "5", Name: "w-creating", Role: constant.NodeRoleNameWorker, Status: constant.StatusCreating, Host: model.Host{Ip: "10.0.0.5"}},
		{ID: "6", Name: "w-back", Role: constant.NodeRoleNameWorker, Status: constant.StatusLost, Host: model.Host{Ip: "10.0.0.6"}},
	}
	kubeNodes := &v1.NodeList{
		Items: []v1.Node{
			makeKubeNode("m1", v1.ConditionTrue, "10.0.0.1"),
			makeKubeNode("w-back", v1.ConditionTrue, "10.0.0.6"),
		},
	}

	got, runningIDs, notReadyIDs, lostIDs := reconcileNodeStatus(dbNodes, kubeNodes, constant.ClusterSourceLocal, "false")
	if len(got) != len(dbNodes) {
		t.Fatalf("expected %d nodes, got %d", len(dbNodes), len(got))
	}
	byName := make(map[string]int)
	for i, n := range got {
		byName[n.Name] = i
	}

	if got[byName["m1"]].Status != constant.StatusRunning || got[byName["m1"]].MissingInK8s {
		t.Fatalf("unexpected m1: %+v", got[byName["m1"]])
	}
	if got[byName["w-gone-running"]].Status != constant.StatusLost || !got[byName["w-gone-running"]].MissingInK8s {
		t.Fatalf("expected w-gone-running immediately Lost & MissingInK8s, got %+v", got[byName["w-gone-running"]])
	}
	if got[byName["w-gone-notready"]].Status != constant.StatusLost || !got[byName["w-gone-notready"]].MissingInK8s {
		t.Fatalf("expected w-gone-notready immediately Lost & MissingInK8s, got %+v", got[byName["w-gone-notready"]])
	}
	if got[byName["w-gone-failed"]].Status != constant.StatusFailed || !got[byName["w-gone-failed"]].MissingInK8s {
		t.Fatalf("expected w-gone-failed keep Failed & MissingInK8s=true, got %+v", got[byName["w-gone-failed"]])
	}
	if got[byName["w-creating"]].Status != constant.StatusCreating || got[byName["w-creating"]].MissingInK8s {
		t.Fatalf("expected w-creating keep Creating & MissingInK8s=false, got %+v", got[byName["w-creating"]])
	}
	if got[byName["w-back"]].Status != constant.StatusRunning || got[byName["w-back"]].MissingInK8s {
		t.Fatalf("expected w-back recover to Running, got %+v", got[byName["w-back"]])
	}
	if len(runningIDs) != 1 || runningIDs[0] != "6" {
		t.Fatalf("unexpected runningIDs: %v", runningIDs)
	}
	if len(notReadyIDs) != 0 {
		t.Fatalf("unexpected notReadyIDs: %v", notReadyIDs)
	}
	if len(lostIDs) != 2 || lostIDs[0] != "2" || lostIDs[1] != "3" {
		t.Fatalf("expected lostIDs [2 3], got %v", lostIDs)
	}

	// Empty kubeNodes should never mark nodes as missing or Lost.
	gotEmpty, _, _, lostEmpty := reconcileNodeStatus(dbNodes, &v1.NodeList{}, constant.ClusterSourceLocal, "false")
	if len(lostEmpty) != 0 {
		t.Fatalf("expected no lost updates for empty kubeNodes, got %v", lostEmpty)
	}
	for _, n := range gotEmpty {
		if n.MissingInK8s {
			t.Fatalf("expected MissingInK8s=false when kubeNodes is empty, got true for %s", n.Name)
		}
	}
}

func TestFindMissingClusterNodes(t *testing.T) {
	allNodes := []model.ClusterNode{
		{ID: "m1", Name: "master-1", Role: constant.NodeRoleNameMaster, Status: constant.StatusRunning},
		{ID: "m2", Name: "master-2", Role: constant.NodeRoleNameMaster, Status: constant.StatusLost},
		{ID: "w1", Name: "worker-1", Role: constant.NodeRoleNameWorker, Status: constant.StatusRunning},
		{ID: "w2", Name: "worker-2", Role: constant.NodeRoleNameWorker, Status: constant.StatusNotReady},
		{ID: "w3", Name: "worker-3", Role: constant.NodeRoleNameWorker, Status: constant.StatusFailed},
		{ID: "w4", Name: "worker-4", Role: constant.NodeRoleNameWorker, Status: constant.StatusTerminating},
	}

	kubeNodes := &v1.NodeList{
		Items: []v1.Node{
			makeKubeNode("master-1", v1.ConditionTrue, "10.0.0.1"),
			makeKubeNode("worker-1", v1.ConditionTrue, "10.0.0.11"),
		},
	}
	missing, lostIDs := findMissingClusterNodes(allNodes, kubeNodes)
	if len(missing) != 3 {
		t.Fatalf("expected 3 missing nodes (master-2, worker-2, worker-3), got %d: %+v", len(missing), missing)
	}
	if len(lostIDs) != 1 || lostIDs[0] != "w2" {
		t.Fatalf("expected lostIDs [w2], got %v", lostIDs)
	}

	// Safety guard: mismatched cluster (0 matched DB nodes) returns nothing.
	mismatchKube := &v1.NodeList{
		Items: []v1.Node{makeKubeNode("other-cluster-node", v1.ConditionTrue, "10.0.9.1")},
	}
	missingMismatch, _ := findMissingClusterNodes(allNodes, mismatchKube)
	if len(missingMismatch) != 0 {
		t.Fatalf("expected 0 missing when no DB node matches live cluster, got %d", len(missingMismatch))
	}

	// Safety guard: when no live master exists in K8s, never flag master nodes for cleanup.
	noMasterKube := &v1.NodeList{
		Items: []v1.Node{makeKubeNode("worker-1", v1.ConditionTrue, "10.0.0.11")},
	}
	missingNoMaster, _ := findMissingClusterNodes(allNodes, noMasterKube)
	for _, n := range missingNoMaster {
		if n.Role == constant.NodeRoleNameMaster {
			t.Fatalf("master node %s should not be marked missing when no live master exists", n.Name)
		}
	}
}

func TestValidateDeleteNodes(t *testing.T) {
	localCluster := &model.Cluster{Source: constant.ClusterSourceLocal, Provider: constant.ClusterProviderBareMetal}
	extCluster := &model.Cluster{Source: constant.ClusterSourceExternal}

	m1 := model.ClusterNode{ID: "m1", Name: "master-1", Role: constant.NodeRoleNameMaster, Status: constant.StatusRunning}
	m2 := model.ClusterNode{ID: "m2", Name: "master-2", Role: constant.NodeRoleNameMaster, Status: constant.StatusLost}
	w1 := model.ClusterNode{ID: "w1", Name: "worker-1", Role: constant.NodeRoleNameWorker, Status: constant.StatusRunning}
	w2 := model.ClusterNode{ID: "w2", Name: "worker-2", Role: constant.NodeRoleNameWorker, Status: constant.StatusLost}
	current := []model.ClusterNode{m1, m2, w1, w2}
	live := map[string]struct{}{"master-1": {}, "worker-1": {}}

	// Deleting live master is forbidden.
	if err := validateDeleteNodes(localCluster, current, []model.ClusterNode{m1}, live, true, false); err == nil || err.Error() != "MASTER_NODE_CAN_NOT_DELETE" {
		t.Fatalf("expected MASTER_NODE_CAN_NOT_DELETE, got %v", err)
	}
	// Deleting absent master when another master remains is allowed.
	if err := validateDeleteNodes(localCluster, current, []model.ClusterNode{m2}, live, true, false); err != nil {
		t.Fatalf("expected absent master deletion allowed when m1 remains, got %v", err)
	}
	// Deleting ALL masters is forbidden even if absent.
	if err := validateDeleteNodes(localCluster, []model.ClusterNode{m2, w1}, []model.ClusterNode{m2}, live, true, true); err == nil || err.Error() != "LAST_MASTER_CAN_NOT_DELETE" {
		t.Fatalf("expected LAST_MASTER_CAN_NOT_DELETE, got %v", err)
	}
	// External cluster: live node rejected without force.
	if err := validateDeleteNodes(extCluster, current, []model.ClusterNode{w1}, live, true, false); err == nil || err.Error() != "EXTERNAL_NODE_STILL_IN_CLUSTER" {
		t.Fatalf("expected EXTERNAL_NODE_STILL_IN_CLUSTER, got %v", err)
	}
	// External cluster: absent node allowed without force.
	if err := validateDeleteNodes(extCluster, current, []model.ClusterNode{w2}, live, true, false); err != nil {
		t.Fatalf("expected external absent node allowed, got %v", err)
	}
}

func TestPlanNodeRemoval(t *testing.T) {
	bareCluster := &model.Cluster{Source: constant.ClusterSourceLocal, Provider: constant.ClusterProviderBareMetal}
	planCluster := &model.Cluster{Source: constant.ClusterSourceLocal, Provider: constant.ClusterProviderPlan}

	wGoneDead := model.ClusterNode{ID: "1", Name: "worker-gone-dead", Role: constant.NodeRoleNameWorker, Status: constant.StatusLost, Host: model.Host{ID: "h1", Ip: "10.0.0.10"}}
	wGoneClean := model.ClusterNode{ID: "2", Name: "worker-gone-clean", Role: constant.NodeRoleNameWorker, Status: constant.StatusLost, Host: model.Host{ID: "h2", Ip: "10.0.0.11"}}
	wGoneDirty := model.ClusterNode{ID: "3", Name: "worker-gone-dirty", Role: constant.NodeRoleNameWorker, Status: constant.StatusLost, Host: model.Host{ID: "h3", Ip: "10.0.0.12"}}
	wLiveReachable := model.ClusterNode{ID: "4", Name: "worker-live-ok", Role: constant.NodeRoleNameWorker, Status: constant.StatusRunning, Host: model.Host{ID: "h4", Ip: "10.0.0.13"}}
	wLiveDead := model.ClusterNode{ID: "5", Name: "worker-live-dead", Role: constant.NodeRoleNameWorker, Status: constant.StatusNotReady, Host: model.Host{ID: "h5", Ip: "10.0.0.14"}}
	mGone := model.ClusterNode{ID: "6", Name: "master-gone", Role: constant.NodeRoleNameMaster, Status: constant.StatusLost, Host: model.Host{ID: "h6", Ip: "10.0.0.15"}}

	live := map[string]struct{}{
		"worker-live-ok":   {},
		"worker-live-dead": {},
	}
	probes := map[string]HostProbeResult{
		"worker-gone-dead":  {Reachable: false, Err: errors.New("timeout")},
		"worker-gone-clean": {Reachable: true, HasKubeArtifacts: false},
		"worker-gone-dirty": {Reachable: true, HasKubeArtifacts: true},
		"worker-live-ok":    {Reachable: true, HasKubeArtifacts: true},
		"worker-live-dead":  {Reachable: false, Err: errors.New("timeout")},
	}

	// Non-force mixed batch on bareMetal.
	plan := planNodeRemoval(bareCluster, []model.ClusterNode{wGoneDead, wGoneClean, wGoneDirty, wLiveReachable, wLiveDead, mGone}, live, true, false, probes)
	if len(plan.RemoveFromK8s) != 2 {
		t.Fatalf("expected 2 nodes in RemoveFromK8s, got %d: %+v", len(plan.RemoveFromK8s), plan.RemoveFromK8s)
	}
	if len(plan.ResetHosts) != 2 || plan.ResetHosts[0].Name != "worker-gone-dirty" || plan.ResetHosts[1].Name != "worker-live-ok" {
		t.Fatalf("expected ResetHosts [worker-gone-dirty, worker-live-ok], got %+v", plan.ResetHosts)
	}
	if len(plan.UnreachableLive) != 1 || plan.UnreachableLive[0].Name != "worker-live-dead" {
		t.Fatalf("expected UnreachableLive [worker-live-dead], got %+v", plan.UnreachableLive)
	}

	// Force delete on manually-deleted dirty node skips reset playbook.
	forcePlan := planNodeRemoval(bareCluster, []model.ClusterNode{wGoneDirty, wLiveDead}, live, true, true, probes)
	if len(forcePlan.RemoveFromK8s) != 1 || forcePlan.RemoveFromK8s[0].Name != "worker-live-dead" {
		t.Fatalf("unexpected force RemoveFromK8s: %+v", forcePlan.RemoveFromK8s)
	}
	if len(forcePlan.ResetHosts) != 0 || len(forcePlan.UnreachableLive) != 0 {
		t.Fatalf("expected no ResetHosts or UnreachableLive in force delete, got reset=%+v unreachable=%+v", forcePlan.ResetHosts, forcePlan.UnreachableLive)
	}

	// Plan cluster skips removeWorkerPlaybook when node is already absent from K8s.
	cloudPlan := planNodeRemoval(planCluster, []model.ClusterNode{wGoneDead}, live, true, false, nil)
	if len(cloudPlan.RemoveFromK8s) != 0 || len(cloudPlan.ResetHosts) != 0 {
		t.Fatalf("expected plan cluster absent node to skip remove & reset playbooks, got %+v", cloudPlan)
	}
}

func TestParseInventoryWithoutProbe(t *testing.T) {
	viper.Set("encrypt.key", "KubeOperator@202")
	cipherPwd, err := encrypt.StringEncrypt("s3cr3t")
	if err != nil {
		t.Fatalf("encrypt failed: %v", err)
	}
	cluster := model.Cluster{
		Name:         "demo",
		NodeNameRule: constant.NodeNameRuleDefault,
		SpecConf:     model.ClusterSpecConf{LbMode: "external"},
		Nodes: []model.ClusterNode{
			{
				Name:   "demo-worker-lost",
				Role:   constant.NodeRoleNameWorker,
				Status: constant.StatusLost,
				Host: model.Host{
					ID:           "h-lost",
					Ip:           "10.0.0.99",
					Port:         22,
					Architecture: "x86_64",
					Credential:   model.Credential{Type: "password", Username: "root", Password: cipherPwd},
				},
			},
			{
				Name:   "demo-master-1",
				Role:   constant.NodeRoleNameMaster,
				Status: constant.StatusRunning,
				Host: model.Host{
					ID:           "h-m1",
					Ip:           "10.0.0.1",
					Port:         22,
					Architecture: "x86_64",
					Os:           "CentOS",
					OsVersion:    "7",
					Credential:   model.Credential{Type: "password", Username: "root", Password: cipherPwd},
				},
			},
		},
	}

	inv := cluster.ParseInventoryWithoutProbe()
	if len(inv.Hosts) != 2 {
		t.Fatalf("expected 2 hosts in inventory, got %d", len(inv.Hosts))
	}
	hostByName := map[string]*struct {
		pwd    string
		lbRole string
	}{}
	for _, h := range inv.Hosts {
		hostByName[h.Name] = &struct {
			pwd    string
			lbRole string
		}{pwd: h.Password, lbRole: h.Vars["lb_role"]}
	}
	if hostByName["demo-master-1"].pwd != "s3cr3t" {
		t.Fatalf("expected decrypted password for master, got %q", hostByName["demo-master-1"].pwd)
	}
	if hostByName["demo-master-1"].lbRole != "master" {
		t.Fatalf("expected active master lb_role=master even when Lost worker appears first, got %q", hostByName["demo-master-1"].lbRole)
	}

	groupHosts := map[string][]string{}
	for _, g := range inv.Groups {
		groupHosts[g.Name] = g.Hosts
	}
	if len(groupHosts["kube-master"]) != 1 || groupHosts["kube-master"][0] != "demo-master-1" {
		t.Fatalf("unexpected kube-master group: %v", groupHosts["kube-master"])
	}
	if len(groupHosts["kube-worker"]) != 0 {
		t.Fatalf("expected Lost worker excluded from kube-worker, got %v", groupHosts["kube-worker"])
	}
	if len(groupHosts["ex_lb"]) != 1 || groupHosts["ex_lb"][0] != "demo-master-1" {
		t.Fatalf("unexpected ex_lb group: %v", groupHosts["ex_lb"])
	}
}
