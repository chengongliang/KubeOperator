package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/sirupsen/logrus"

	"github.com/KubeOperator/KubeOperator/pkg/constant"
	"github.com/KubeOperator/KubeOperator/pkg/db"
	"github.com/KubeOperator/KubeOperator/pkg/dto"
	"github.com/KubeOperator/KubeOperator/pkg/logger"
	"github.com/KubeOperator/KubeOperator/pkg/model"
	"github.com/KubeOperator/KubeOperator/pkg/repository"
	"github.com/KubeOperator/KubeOperator/pkg/service/cluster/adm"
	"github.com/KubeOperator/KubeOperator/pkg/util/ansible"
	clusterUtil "github.com/KubeOperator/KubeOperator/pkg/util/cluster"
)

type ClusterUpgradeService interface {
	Upgrade(upgrade dto.ClusterUpgrade) error
	Preflight(upgrade dto.ClusterUpgrade) (*dto.ClusterUpgradePreflightResult, error)
	MigrateRuntime(req dto.ClusterRuntimeMigrate) error
}

func NewClusterUpgradeService() ClusterUpgradeService {
	return &clusterUpgradeService{
		clusterService: NewClusterService(),
		msgService:     NewMsgService(),
		clusterRepo:    repository.NewClusterRepository(),
		taskLogService: NewTaskLogService(),
	}
}

type clusterUpgradeService struct {
	clusterService ClusterService
	msgService     MsgService
	clusterRepo    repository.ClusterRepository
	taskLogService TaskLogService
}

func (c *clusterUpgradeService) Upgrade(upgrade dto.ClusterUpgrade) error {
	loginfo, _ := json.Marshal(upgrade)
	logger.Log.WithFields(logrus.Fields{"cluster_upgrade_info": string(loginfo)}).Debugf("start to upgrade the cluster %s", upgrade.ClusterName)

	cluster, err := c.clusterRepo.GetWithPreload(upgrade.ClusterName, []string{"SpecConf", "SpecNetwork", "SpecRuntime", "Secret", "Nodes", "Nodes.Host", "Nodes.Host.Credential", "Nodes.Host.Zone", "MultiClusterRepositories"})
	if err != nil {
		return fmt.Errorf("can not get cluster %s error %s", upgrade.ClusterName, err.Error())
	}
	if cluster.Source == constant.ClusterSourceExternal {
		return errors.New("CLUSTER_IS_NOT_LOCAL")
	}
	if cluster.Status != constant.StatusRunning && cluster.Status != constant.StatusFailed {
		return fmt.Errorf("cluster status error %s", cluster.Status)
	}

	targetVersion := upgrade.Version
	if targetVersion == "" {
		targetVersion = cluster.UpgradeVersion
	}
	if targetVersion == "" {
		return errors.New("UPGRADE_VERSION_REQUIRED")
	}
	// Always validate version skew, runtime, and etcd upgrade path before mutating state.
	checkItems, _ := ValidateUpgradeVersionAndRuntime(cluster.Version, targetVersion, cluster.SpecRuntime.RuntimeType)
	for _, item := range checkItems {
		if item.Level == dto.PreflightLevelError {
			return fmt.Errorf("upgrade preflight failed [%s]: %s", item.Name, item.Message)
		}
	}
	if oldM, err1 := adm.GetManiFestBy(cluster.Version); err1 == nil {
		if newM, err2 := adm.GetManiFestBy(targetVersion); err2 == nil {
			if etcdItem := ValidateEtcdUpgradePath(oldM.GetVars()["etcd_version"], newM.GetVars()["etcd_version"]); etcdItem != nil && etcdItem.Level == dto.PreflightLevelError {
				return fmt.Errorf("upgrade preflight failed [%s]: %s", etcdItem.Name, etcdItem.Message)
			}
		}
	}

	tasklog, _ := c.taskLogService.GetByID(cluster.CurrentTaskID)
	if tasklog.ID != "" {
		cluster.TaskLog = tasklog
	}

	//从错误后继续
	if cluster.TaskLog.Phase == constant.TaskLogStatusFailed && cluster.TaskLog.Type == constant.TaskLogTypeClusterUpgrade {
		if err := c.taskLogService.RestartTask(&cluster, constant.TaskLogTypeClusterUpgrade); err != nil {
			return err
		}
	} else {
		isON := c.taskLogService.IsTaskOn(upgrade.ClusterName)
		if isON {
			return errors.New("TASK_IN_EXECUTION")
		}
		cluster.TaskLog = model.TaskLog{
			ClusterID: cluster.ID,
			Type:      constant.TaskLogTypeClusterUpgrade,
			Phase:     constant.TaskLogStatusWaiting,
		}
		if err := c.taskLogService.Save(&cluster.TaskLog); err != nil {
			return fmt.Errorf("reset contidion err %s", err.Error())
		}
	}

	// 创建日志
	writer, err := ansible.CreateAnsibleLogWriterWithId(cluster.Name, cluster.TaskLog.ID)
	if err != nil {
		_ = c.msgService.SendMsg(constant.ClusterUpgrade, constant.Cluster, cluster, false, map[string]string{"errMsg": err.Error(), "detailName": cluster.Name})
		return fmt.Errorf("create log error %s", err.Error())
	}
	cluster.UpgradeVersion = targetVersion
	cluster.Status = constant.StatusUpgrading
	cluster.CurrentTaskID = cluster.TaskLog.ID
	if err := c.clusterRepo.Save(&cluster); err != nil {
		_ = writer.Close()
		_ = c.msgService.SendMsg(constant.ClusterUpgrade, constant.Cluster, cluster, false, map[string]string{"errMsg": err.Error(), "detailName": cluster.Name})
		return fmt.Errorf("save cluster spec error %s", err.Error())
	}

	logger.Log.Infof("update db data of cluster %s successful, now start to upgrade cluster (strategy=%s)", cluster.Name, upgrade.NormalizedStrategy())
	if upgrade.NormalizedStrategy() == dto.UpgradeStrategyLegacy {
		go c.do(&cluster, writer)
	} else {
		go c.doRollingUpgrade(&cluster, upgrade, writer)
	}
	return nil
}

func (c *clusterUpgradeService) doRollingUpgrade(cluster *model.Cluster, req dto.ClusterUpgrade, writer io.WriteCloser) {
	if writer != nil {
		defer writer.Close()
	}

	fail := func(err error) {
		logger.Log.Errorf("cluster %s rolling upgrade failed: %v", cluster.Name, err)
		_ = c.taskLogService.End(&cluster.TaskLog, false, err.Error())
		cluster.Status = constant.StatusFailed
		cluster.Message = err.Error()
		_ = c.clusterRepo.Save(cluster)
		_ = c.msgService.SendMsg(constant.ClusterUpgrade, constant.Cluster, cluster, false, map[string]string{"errMsg": err.Error(), "detailName": cluster.Name})
	}

	oldManifest, err := adm.GetManiFestBy(cluster.Version)
	if err != nil {
		fail(fmt.Errorf("load current manifest %s failed: %w", cluster.Version, err))
		return
	}
	newManifest, err := adm.GetManiFestBy(cluster.UpgradeVersion)
	if err != nil {
		fail(fmt.Errorf("load target manifest %s failed: %w", cluster.UpgradeVersion, err))
		return
	}

	kubeClient, err := clusterUtil.NewClusterClient(cluster)
	if err != nil {
		fail(fmt.Errorf("create kubernetes client failed: %w", err))
		return
	}

	masters, workers := adm.ExtractClusterRoles(*cluster)
	if len(masters) == 0 {
		fail(errors.New("cluster has no running master nodes"))
		return
	}

	cfg := adm.RollingUpgradeConfig{
		ClusterName:        cluster.Name,
		CurrentVersion:     cluster.Version,
		TargetVersion:      cluster.UpgradeVersion,
		RuntimeType:        cluster.SpecRuntime.RuntimeType,
		OldVars:            oldManifest.GetVars(),
		NewVars:            newManifest.GetVars(),
		Masters:            masters,
		Workers:            workers,
		MasterSSH:          adm.FirstMasterSSHConfig(*cluster),
		MaxUnavailable:     req.NormalizedMaxUnavailable(),
		DrainOptions:       adm.BuildDrainOptionsFromUpgrade(req),
		SkipRuntimeUpgrade: req.SkipRuntimeUpgrade,
		AllowCgroupV1:      req.AllowCgroupV1,
	}

	cluster.TaskLog.Phase = constant.TaskLogStatusRunning
	_ = c.taskLogService.Save(&cluster.TaskLog)

	runner := &adm.RollingRunner{
		KobeFactory: adm.NewTargetKobeFactory(*cluster),
		KubeClient:  kubeClient,
		Writer:      writer,
		OnProgress: func(details []model.TaskLogDetail) {
			cluster.TaskLog.Phase = constant.TaskLogStatusRunning
			cluster.TaskLog.Details = details
			if err := c.taskLogService.Save(&cluster.TaskLog); err != nil {
				logger.Log.Errorf("save rolling upgrade progress failed: %v", err)
			}
		},
	}

	details, err := runner.ExecuteUpgrade(context.Background(), cfg, cluster.TaskLog.Details)
	cluster.TaskLog.Details = details
	if err != nil {
		fail(err)
		return
	}

	if err := c.taskLogService.End(&cluster.TaskLog, true, ""); err != nil {
		logger.Log.Infof("save task failed %v", err)
	}
	logger.Log.Infof("cluster %s rolling upgrade to %s successful!", cluster.Name, cluster.UpgradeVersion)
	cluster.Status = constant.StatusRunning
	cluster.Message = ""
	cluster.CurrentTaskID = ""
	cluster.Version = cluster.UpgradeVersion
	_ = c.clusterRepo.Save(cluster)

	if err := c.updateToolVersion(cluster.Version, cluster.ID); err != nil {
		logger.Log.Infof("update tool version of cluster %s failed, err: %v", cluster.Name, err)
	}
	_ = c.msgService.SendMsg(constant.ClusterUpgrade, constant.Cluster, cluster, true, map[string]string{"detailName": cluster.Name})
}

func (c *clusterUpgradeService) MigrateRuntime(req dto.ClusterRuntimeMigrate) error {
	if req.TargetRuntime == "" {
		req.TargetRuntime = "containerd"
	}
	if req.TargetRuntime != "containerd" {
		return fmt.Errorf("unsupported target runtime %q (only containerd is supported)", req.TargetRuntime)
	}

	cluster, err := c.clusterRepo.GetWithPreload(req.ClusterName, []string{"SpecConf", "SpecNetwork", "SpecRuntime", "Secret", "Nodes", "Nodes.Host", "Nodes.Host.Credential", "Nodes.Host.Zone", "MultiClusterRepositories"})
	if err != nil {
		return fmt.Errorf("can not get cluster %s error %s", req.ClusterName, err.Error())
	}
	if cluster.Source == constant.ClusterSourceExternal {
		return errors.New("CLUSTER_IS_NOT_LOCAL")
	}
	if cluster.Status != constant.StatusRunning && cluster.Status != constant.StatusFailed {
		return fmt.Errorf("cluster status error %s", cluster.Status)
	}
	if cluster.SpecRuntime.RuntimeType != "docker" {
		return fmt.Errorf("cluster %s runtime is already %q (expected docker)", cluster.Name, cluster.SpecRuntime.RuntimeType)
	}

	tasklog, _ := c.taskLogService.GetByID(cluster.CurrentTaskID)
	if tasklog.ID != "" {
		cluster.TaskLog = tasklog
	}
	if cluster.TaskLog.Phase == constant.TaskLogStatusFailed && cluster.TaskLog.Type == constant.TaskLogTypeClusterRuntimeMigrate {
		if err := c.taskLogService.RestartTask(&cluster, constant.TaskLogTypeClusterRuntimeMigrate); err != nil {
			return err
		}
	} else {
		if c.taskLogService.IsTaskOn(req.ClusterName) {
			return errors.New("TASK_IN_EXECUTION")
		}
		cluster.TaskLog = model.TaskLog{
			ClusterID: cluster.ID,
			Type:      constant.TaskLogTypeClusterRuntimeMigrate,
			Phase:     constant.TaskLogStatusWaiting,
		}
		if err := c.taskLogService.Save(&cluster.TaskLog); err != nil {
			return fmt.Errorf("init runtime migrate tasklog failed: %w", err)
		}
	}

	writer, err := ansible.CreateAnsibleLogWriterWithId(cluster.Name, cluster.TaskLog.ID)
	if err != nil {
		return fmt.Errorf("create log error %s", err.Error())
	}
	cluster.Status = constant.StatusUpgrading
	cluster.CurrentTaskID = cluster.TaskLog.ID
	if err := c.clusterRepo.Save(&cluster); err != nil {
		_ = writer.Close()
		return fmt.Errorf("save cluster status failed: %w", err)
	}

	go c.doRuntimeMigrate(&cluster, req, writer)
	return nil
}

func (c *clusterUpgradeService) doRuntimeMigrate(cluster *model.Cluster, req dto.ClusterRuntimeMigrate, writer io.WriteCloser) {
	if writer != nil {
		defer writer.Close()
	}

	fail := func(err error) {
		logger.Log.Errorf("cluster %s runtime migration failed: %v", cluster.Name, err)
		_ = c.taskLogService.End(&cluster.TaskLog, false, err.Error())
		cluster.Status = constant.StatusFailed
		cluster.Message = err.Error()
		_ = c.clusterRepo.Save(cluster)
		_ = c.msgService.SendMsg(constant.ClusterUpgrade, constant.Cluster, cluster, false, map[string]string{"errMsg": err.Error(), "detailName": cluster.Name})
	}

	kubeClient, err := clusterUtil.NewClusterClient(cluster)
	if err != nil {
		fail(fmt.Errorf("create kubernetes client failed: %w", err))
		return
	}

	masters, workers := adm.ExtractClusterRoles(*cluster)
	if len(masters) == 0 {
		fail(errors.New("cluster has no running master nodes"))
		return
	}

	containerdVer := req.ContainerdVersion
	if containerdVer == "" {
		if manifest, mErr := adm.GetManiFestBy(cluster.Version); mErr == nil {
			containerdVer = manifest.GetVars()["containerd_version"]
		}
	}
	if containerdVer == "" {
		containerdVer = "1.6.28"
	}

	cfg := adm.RuntimeMigrateConfig{
		ClusterName:       cluster.Name,
		ClusterVersion:    cluster.Version,
		ContainerdVersion: containerdVer,
		Masters:           masters,
		Workers:           workers,
		MasterSSH:         adm.FirstMasterSSHConfig(*cluster),
		MaxUnavailable:    req.NormalizedMaxUnavailable(),
		DrainOptions:      adm.BuildDrainOptionsFromMigrate(req),
	}

	cluster.TaskLog.Phase = constant.TaskLogStatusRunning
	_ = c.taskLogService.Save(&cluster.TaskLog)

	runner := &adm.RollingRunner{
		KobeFactory: adm.NewTargetKobeFactory(*cluster),
		KubeClient:  kubeClient,
		Writer:      writer,
		OnProgress: func(details []model.TaskLogDetail) {
			cluster.TaskLog.Phase = constant.TaskLogStatusRunning
			cluster.TaskLog.Details = details
			if err := c.taskLogService.Save(&cluster.TaskLog); err != nil {
				logger.Log.Errorf("save runtime migration progress failed: %v", err)
			}
		},
	}

	details, err := runner.ExecuteRuntimeMigrate(context.Background(), cfg, cluster.TaskLog.Details)
	cluster.TaskLog.Details = details
	if err != nil {
		fail(err)
		return
	}

	if err := db.DB.Model(&model.ClusterSpecRuntime{}).
		Where("cluster_id = ?", cluster.ID).
		Updates(map[string]interface{}{"runtime_type": "containerd"}).Error; err != nil {
		fail(fmt.Errorf("update cluster runtime_type to containerd failed: %w", err))
		return
	}

	_ = c.taskLogService.End(&cluster.TaskLog, true, "")
	cluster.Status = constant.StatusRunning
	cluster.Message = ""
	cluster.CurrentTaskID = ""
	_ = c.clusterRepo.Save(cluster)
	_ = c.msgService.SendMsg(constant.ClusterUpgrade, constant.Cluster, cluster, true, map[string]string{"detailName": cluster.Name})
}

func (c *clusterUpgradeService) do(cluster *model.Cluster, writer io.WriteCloser) {
	if writer != nil {
		defer writer.Close()
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	admCluster := adm.NewAnsibleHelper(*cluster, writer)
	statusChan := make(chan adm.AnsibleHelper)
	go c.doUpgrade(ctx, *admCluster, statusChan)
	for {
		result := <-statusChan
		cluster.TaskLog.Phase = result.Status
		cluster.TaskLog.Message = result.Message
		cluster.TaskLog.Details = result.LogDetail
		switch result.Status {
		case constant.TaskLogStatusSuccess:
			if err := c.taskLogService.End(&cluster.TaskLog, true, ""); err != nil {
				logger.Log.Infof("save task failed %v", err)
			}
			logger.Log.Infof("cluster %s upgrade successful!", cluster.Name)
			cluster.Status = constant.StatusRunning
			cluster.Message = result.Message
			cluster.CurrentTaskID = ""
			if cluster.UpgradeVersion != "" {
				cluster.Version = cluster.UpgradeVersion
			}
			_ = c.clusterRepo.Save(cluster)
			if err := c.updateToolVersion(cluster.Version, cluster.ID); err != nil {
				logger.Log.Infof("update tool version of cluster %s failed, err: %v", cluster.Name, err)
			}
			_ = c.msgService.SendMsg(constant.ClusterUpgrade, constant.Cluster, cluster, true, map[string]string{"detailName": cluster.Name})
			return
		case constant.TaskLogStatusFailed:
			if err := c.taskLogService.End(&cluster.TaskLog, false, result.Message); err != nil {
				logger.Log.Infof("save task failed %v", err)
			}
			logger.Log.Infof("cluster %s upgrade failed!", cluster.Name)
			cluster.Status = constant.StatusFailed
			cluster.Message = result.Message
			_ = c.clusterRepo.Save(cluster)
			_ = c.msgService.SendMsg(constant.ClusterUpgrade, constant.Cluster, cluster, false, map[string]string{"errMsg": result.Message, "detailName": cluster.Name})
			return
		default:
			if err := c.taskLogService.Save(&cluster.TaskLog); err != nil {
				logger.Log.Infof("save task failed %v", err)
			}
		}
	}
}

func (c clusterUpgradeService) doUpgrade(ctx context.Context, aHelper adm.AnsibleHelper, statusChan chan adm.AnsibleHelper) {
	ad := adm.NewClusterAdm()
	for {
		if err := ad.OnUpgrade(&aHelper); err != nil {
			aHelper.Message = err.Error()
		}
		select {
		case <-ctx.Done():
			return
		case statusChan <- aHelper:
		}
		time.Sleep(5 * time.Second)
	}
}

func (c clusterUpgradeService) updateToolVersion(version, clusterID string) error {
	var (
		tools    []model.ClusterTool
		manifest model.ClusterManifest
		toolVars []model.VersionHelp
	)
	if err := db.DB.Where("name = ?", version).First(&manifest).Error; err != nil {
		return fmt.Errorf("get manifest error %s", err.Error())
	}
	if err := db.DB.Where("cluster_id = ?", clusterID).Find(&tools).Error; err != nil {
		return fmt.Errorf("get tools error %s", err.Error())
	}
	if err := json.Unmarshal([]byte(manifest.ToolVars), &toolVars); err != nil {
		return fmt.Errorf("unmarshal manifest.toolvar error %s", err.Error())
	}
	for _, tool := range tools {
		for _, item := range toolVars {
			if tool.Name == item.Name {
				if tool.Version != item.Version {
					if tool.Status == constant.StatusWaiting {
						tool.Version = item.Version
					} else {
						tool.HigherVersion = item.Version
					}
					if err := db.DB.Save(&tool).Error; err != nil {
						return fmt.Errorf("update tool version error %s", err.Error())
					}
				}
				break
			}
		}
	}
	return nil
}
