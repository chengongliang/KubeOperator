package dto

import (
	"github.com/KubeOperator/KubeOperator/pkg/constant"
	"github.com/KubeOperator/KubeOperator/pkg/model"
	clusterUtil "github.com/KubeOperator/KubeOperator/pkg/util/cluster"
)

type Cluster struct {
	model.Cluster
	NodeSize               int    `json:"nodeSize"`
	ProjectName            string `json:"projectName"`
	MultiClusterRepository string `json:"multiClusterRepository"`
}

type ClusterPage struct {
	Items []Cluster `json:"items"`
	Total int       `json:"total"`
}

type ClusterSecret struct {
	model.ClusterSecret
}

type ClusterNode struct {
	model.ClusterNode
}

type NodeCreate struct {
	HostName string `json:"hostName"`
	Role     string `json:"role"`
}

type ClusterCreate struct {
	Name          string `json:"name" binding:"required"`
	ProjectName   string `json:"projectName"`
	NodeNameRule  string `json:"nodeNameRule" binding:"required"`
	Version       string `json:"version" binding:"required"`
	Architectures string `json:"architectures"`
	Provider      string `json:"provider"`
	Plan          string `json:"plan"`
	YumOperate    string `json:"yumOperate"`

	NetworkType             string `json:"networkType"`
	CiliumVersion           string `json:"ciliumVersion"`
	CiliumTunnelMode        string `json:"ciliumTunnelMode"`
	CiliumNativeRoutingCidr string `json:"ciliumNativeRoutingCidr"`
	FlannelBackend          string `json:"flannelBackend"`
	CalicoIpv4PoolIpip      string `json:"calicoIpv4PoolIpip"`
	NetworkInterface        string `json:"networkInterface"`
	NetworkCidr             string `json:"networkCidr"`

	KubePodSubnet            string `json:"kubePodSubnet"`
	MaxNodePodNum            int    `json:"maxNodePodNum"`
	MaxNodeNum               int    `json:"maxNodeNum"`
	KubeServiceSubnet        string `json:"kubeServiceSubnet"`
	KubeProxyMode            string `json:"kubeProxyMode"`
	CgroupDriver             string `json:"cgroupDriver"`
	KubeDnsDomain            string `json:"kubeDnsDomain"`
	KubernetesAudit          string `json:"kubernetesAudit"`
	NodeportAddress          string `json:"nodeportAddress"`
	KubeServiceNodePortRange string `json:"kubeServiceNodePortRange"`

	RuntimeType          string `json:"runtimeType"`
	DockerMirrorRegistry string `json:"dockerMirrorRegistry"`
	DockerRemoteApi      string `json:"dockerRemoteApi"`
	DockerSubnet         string `json:"dockerSubnet"`
	DockerStorageDir     string `json:"dockerStorageDir"`
	ContainerdStorageDir string `json:"containerdStorageDir"`

	HelmVersion             string `json:"helmVersion"`
	EnableDnsCache          string `json:"enableDnsCache"`
	DnsCacheVersion         string `json:"dnsCacheVersion"`
	IngressControllerType   string `json:"ingressControllerType"`
	SupportGpu              string `json:"supportGpu"`
	EtcdDataDir             string `json:"etcdDataDir"`
	EtcdSnapshotCount       int    `json:"etcdSnapshotCount"`
	EtcdCompactionRetention int    `json:"etcdCompactionRetention"`
	EtcdMaxRequest          int    `json:"etcdMaxRequest"`
	EtcdQuotaBackend        int    `json:"etcdQuotaBackend"`

	LbMode             string       `json:"lbMode"`
	LbKubeApiserverIp  string       `json:"lbKubeApiserverIp"`
	KubeApiServerPort  int          `json:"kubeApiServerPort"`
	MasterScheduleType string       `json:"masterScheduleType"`
	WorkerAmount       int          `json:"workerAmount"`
	Nodes              []NodeCreate `json:"nodes"`
}

type ClusterBatch struct {
	Items     []Cluster
	Operation string
}

type Endpoint struct {
	Address string
	Port    int
}

type ClusterWithEndpoint struct {
	Cluster  model.Cluster
	Endpoint Endpoint
}

type WebkubectlToken struct {
	Token string `json:"token"`
}

type IsClusterNameExist struct {
	IsExist bool `json:"isExist"`
}

const (
	UpgradeStrategyRolling = "rolling"
	UpgradeStrategyLegacy  = "legacy"

	PreflightLevelPass  = "PASS"
	PreflightLevelWarn  = "WARN"
	PreflightLevelError = "ERROR"
)

type ClusterUpgrade struct {
	ClusterName         string `json:"clusterName"`
	Version             string `json:"version"`
	Strategy            string `json:"strategy"`            // "rolling" (default) or "legacy"
	MaxUnavailable      int    `json:"maxUnavailable"`      // worker batch concurrency, default 1
	DrainTimeoutSeconds int    `json:"drainTimeoutSeconds"` // per-node drain timeout, default 300
	IgnoreDaemonSets    *bool  `json:"ignoreDaemonSets"`    // default true
	DeleteEmptyDirData  *bool  `json:"deleteEmptyDirData"`  // default true
	ForceDrain          bool   `json:"forceDrain"`          // default false
	SkipRuntimeUpgrade  bool   `json:"skipRuntimeUpgrade"`  // default false
	AllowCgroupV1       bool   `json:"allowCgroupV1"`       // explicit opt-in for K8s >= 1.35 on cgroup v1 nodes
}

func (u *ClusterUpgrade) NormalizedStrategy() string {
	if u.Strategy == UpgradeStrategyLegacy {
		return UpgradeStrategyLegacy
	}
	return UpgradeStrategyRolling
}

func (u *ClusterUpgrade) NormalizedMaxUnavailable() int {
	if u.MaxUnavailable <= 0 {
		return 1
	}
	return u.MaxUnavailable
}

func (u *ClusterUpgrade) NormalizedDrainTimeoutSeconds() int {
	if u.DrainTimeoutSeconds <= 0 {
		return 300
	}
	return u.DrainTimeoutSeconds
}

func (u *ClusterUpgrade) ShouldIgnoreDaemonSets() bool {
	if u.IgnoreDaemonSets == nil {
		return true
	}
	return *u.IgnoreDaemonSets
}

func (u *ClusterUpgrade) ShouldDeleteEmptyDirData() bool {
	if u.DeleteEmptyDirData == nil {
		return true
	}
	return *u.DeleteEmptyDirData
}

type ClusterUpgradePreflightItem struct {
	Name    string `json:"name"`
	Level   string `json:"level"` // PASS | WARN | ERROR
	Message string `json:"message"`
}

type UpgradeRoadmapStep struct {
	Version           string   `json:"version"`
	IsActive          bool     `json:"isActive"`
	IsCurrent         bool     `json:"isCurrent"`
	IsNext            bool     `json:"isNext"`
	EtcdVersion       string   `json:"etcdVersion,omitempty"`
	ContainerdVersion string   `json:"containerdVersion,omitempty"`
	CoreDNSVersion    string   `json:"corednsVersion,omitempty"`
	Milestones        []string `json:"milestones,omitempty"`
}

type ClusterUpgradePreflightResult struct {
	ClusterName        string                        `json:"clusterName"`
	CurrentVersion     string                        `json:"currentVersion"`
	TargetVersion      string                        `json:"targetVersion"`
	RuntimeType        string                        `json:"runtimeType"`
	NeedRuntimeMigrate bool                          `json:"needRuntimeMigrate"`
	NeedCgroupV2       bool                          `json:"needCgroupV2"`
	CanUpgrade         bool                          `json:"canUpgrade"`
	LatestVersion      string                        `json:"latestVersion,omitempty"`
	UpgradeRoadmap     []UpgradeRoadmapStep          `json:"upgradeRoadmap,omitempty"`
	Items              []ClusterUpgradePreflightItem `json:"items"`
}

type ClusterRuntimeMigrate struct {
	ClusterName         string `json:"clusterName"`
	TargetRuntime       string `json:"targetRuntime"`       // "containerd"
	ContainerdVersion   string `json:"containerdVersion"`   // optional override, e.g. "1.6.28"
	MaxUnavailable      int    `json:"maxUnavailable"`      // worker batch size, default 1
	DrainTimeoutSeconds int    `json:"drainTimeoutSeconds"` // default 300
	IgnoreDaemonSets    *bool  `json:"ignoreDaemonSets"`    // default true
	DeleteEmptyDirData  *bool  `json:"deleteEmptyDirData"`  // default true
	ForceDrain          bool   `json:"forceDrain"`          // default false
}

func (m *ClusterRuntimeMigrate) NormalizedMaxUnavailable() int {
	if m.MaxUnavailable <= 0 {
		return 1
	}
	return m.MaxUnavailable
}

func (m *ClusterRuntimeMigrate) NormalizedDrainTimeoutSeconds() int {
	if m.DrainTimeoutSeconds <= 0 {
		return 300
	}
	return m.DrainTimeoutSeconds
}

func (m *ClusterRuntimeMigrate) ShouldIgnoreDaemonSets() bool {
	if m.IgnoreDaemonSets == nil {
		return true
	}
	return *m.IgnoreDaemonSets
}

func (m *ClusterRuntimeMigrate) ShouldDeleteEmptyDirData() bool {
	if m.DeleteEmptyDirData == nil {
		return true
	}
	return *m.DeleteEmptyDirData
}

type ClusterHealth struct {
	Level string              `json:"level"`
	Hooks []ClusterHealthHook `json:"hooks"`
}

type ClusterHealthHook struct {
	Name        string `json:"name"`
	Level       string `json:"level"`
	Msg         string `json:"msg"`
	AdjustValue string `json:"adjustValue"`
}

type ClusterRecoverItem struct {
	Name   string `json:"name"`
	Method string `json:"method"`
	Result string `json:"result"`
	Msg    string `json:"msg"`
}
type ClusterInfo struct {
	Name     string `json:"name"`
	Provider string `json:"provider"`
}

type ClusterLoad struct {
	Name          string `json:"name"`
	Router        string `json:"router"`
	Architectures string `json:"architectures"`

	AuthenticationMode string `json:"authenticationMode"`
	ApiServer          string `json:"apiServer"`
	Token              string `json:"token"`
	CertDataStr        string `json:"certDataStr"`
	KeyDataStr         string `json:"keyDataStr"`
	ConfigContent      string `json:"configContent"`
}

type ClusterLoadInfo struct {
	Name                     string `json:"name"`
	NodeNameRule             string `json:"nodeNameRule"`
	Version                  string `json:"version"`
	Architectures            string `json:"architectures"`
	LbMode                   string `json:"lbMode"`
	LbKubeApiserverIp        string `json:"lbKubeApiserverIp"`
	KubeApiServerPort        int    `json:"kubeApiServerPort"`
	KubeServiceNodePortRange string `json:"kubeServiceNodePortRange"`
	NodeportAddress          string `json:"nodeportAddress"`
	KubeProxyMode            string `json:"kubeProxyMode"`
	NetworkType              string `json:"networkType"`
	KubeDnsDomain            string `json:"kubeDnsDomain"`
	KubernetesAudit          string `json:"kubernetesAudit"`
	RuntimeType              string `json:"runtimeType"`
	MasterScheduleType       string `json:"masterScheduleType"`

	KubePodSubnet         string         `json:"kubePodSubnet"`
	KubeServiceSubnet     string         `json:"kubeServiceSubnet"`
	MaxNodeNum            int            `json:"maxNodeNum"`
	MaxNodePodNum         int            `json:"maxNodePodNum"`
	KubeMaxPods           int            `json:"kubeMaxPods"`
	KubeNetworkNodePrefix int            `json:"kubeNetworkNodePrefix"`
	Nodes                 []NodesFromK8s `json:"nodes"`
}

type NodesFromK8s struct {
	Name         string `json:"name"`
	Port         int    `json:"port"`
	Ip           string `json:"ip"`
	Architecture string `json:"architecture"`
	Role         string `json:"role"`
	CredentialID string `json:"credentialID"`
}

func (c ClusterCreate) ClusterCreateDto2Mo() *model.Cluster {
	cluster := model.Cluster{
		Name:          c.Name,
		NodeNameRule:  c.NodeNameRule,
		Source:        constant.ClusterSourceLocal,
		Architectures: c.Architectures,
		Provider:      c.Provider,
		Version:       c.Version,
		Status:        constant.StatusWaiting,
	}
	cluster.SpecNetwork = model.ClusterSpecNetwork{
		NetworkType:             c.NetworkType,
		CiliumVersion:           c.CiliumVersion,
		CiliumTunnelMode:        c.CiliumTunnelMode,
		CiliumNativeRoutingCidr: c.CiliumNativeRoutingCidr,
		FlannelBackend:          c.FlannelBackend,
		CalicoIpv4PoolIpip:      c.CalicoIpv4PoolIpip,
		NetworkInterface:        c.NetworkInterface,
		NetworkCidr:             c.NetworkCidr,

		Status: constant.StatusRunning,
	}
	cluster.SpecRuntime = model.ClusterSpecRuntime{
		RuntimeType:          c.RuntimeType,
		DockerMirrorRegistry: c.DockerMirrorRegistry,
		DockerRemoteApi:      c.DockerRemoteApi,
		DockerStorageDir:     c.DockerStorageDir,
		ContainerdStorageDir: c.ContainerdStorageDir,
		DockerSubnet:         c.DockerSubnet,

		HelmVersion: c.HelmVersion,

		Status: constant.StatusRunning,
	}
	cluster.SpecConf = model.ClusterSpecConf{
		YumOperate: c.YumOperate,

		MaxNodeNum:        c.MaxNodeNum,
		WorkerAmount:      c.WorkerAmount,
		KubePodSubnet:     c.KubePodSubnet,
		KubeServiceSubnet: c.KubeServiceSubnet,

		KubeProxyMode:            c.KubeProxyMode,
		CgroupDriver:             c.CgroupDriver,
		KubeDnsDomain:            c.KubeDnsDomain,
		KubernetesAudit:          c.KubernetesAudit,
		NodeportAddress:          c.NodeportAddress,
		KubeServiceNodePortRange: c.KubeServiceNodePortRange,

		EtcdDataDir:             c.EtcdDataDir,
		EtcdSnapshotCount:       c.EtcdSnapshotCount,
		EtcdCompactionRetention: c.EtcdCompactionRetention,
		EtcdMaxRequest:          c.EtcdMaxRequest,
		EtcdQuotaBackend:        c.EtcdQuotaBackend,

		MasterScheduleType: c.MasterScheduleType,
		LbMode:             c.LbMode,
		LbKubeApiserverIp:  c.LbKubeApiserverIp,
		KubeApiServerPort:  c.KubeApiServerPort,
		AuthenticationMode: constant.AuthenticationModeBearer,

		Status: constant.StatusRunning,
	}
	if c.Provider == constant.ClusterProviderPlan {
		cluster.SpecConf.WorkerAmount = c.WorkerAmount
	}

	cluster.TaskLog = model.TaskLog{
		Type:  constant.TaskLogTypeClusterCreate,
		Phase: constant.StatusWaiting,
	}
	cluster.Secret = model.ClusterSecret{
		KubeadmToken: clusterUtil.GenerateKubeadmToken(),
	}

	nodeMask := clusterUtil.GetNodeCIDRMaskSize(c.MaxNodePodNum)
	cluster.SpecConf.KubeMaxPods = clusterUtil.MaxNodePodNumMap[nodeMask]
	cluster.SpecConf.KubeNetworkNodePrefix = nodeMask
	return &cluster
}
