package service

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"time"

	"github.com/KubeOperator/KubeOperator/pkg/db"
	"github.com/KubeOperator/KubeOperator/pkg/util/ansible"

	"github.com/KubeOperator/KubeOperator/pkg/cloud_storage"
	"github.com/KubeOperator/KubeOperator/pkg/constant"
	"github.com/KubeOperator/KubeOperator/pkg/controller/page"
	"github.com/KubeOperator/KubeOperator/pkg/dto"
	"github.com/KubeOperator/KubeOperator/pkg/logger"
	"github.com/KubeOperator/KubeOperator/pkg/model"
	"github.com/KubeOperator/KubeOperator/pkg/model/common"
	"github.com/KubeOperator/KubeOperator/pkg/repository"
	"github.com/KubeOperator/KubeOperator/pkg/service/cluster/adm"
	"github.com/KubeOperator/KubeOperator/pkg/service/cluster/adm/phases/backup"
)

type CLusterBackupFileService interface {
	Page(num, size int, clusterName string) (*page.Page, error)
	Create(creation dto.ClusterBackupFileCreate) (*dto.ClusterBackupFile, error)
	Batch(op dto.ClusterBackupFileOp) error
	Backup(creation dto.ClusterBackupFileCreate) error
	BackupSync(creation dto.ClusterBackupFileCreate) error
	Restore(restore dto.ClusterBackupFileRestore) error
	Delete(name string) error
	LocalRestore(clusterName string, file []byte) error
}

type cLusterBackupFileService struct {
	clusterBackupFileRepo           repository.ClusterBackupFileRepository
	clusterService                  ClusterService
	clusterRepo                     repository.ClusterRepository
	taskLogService                  TaskLogService
	clusterBackupStrategyRepository repository.ClusterBackupStrategyRepository
	backupAccountRepository         repository.BackupAccountRepository
	msgService                      MsgService
}

func NewClusterBackupFileService() CLusterBackupFileService {
	return &cLusterBackupFileService{
		clusterBackupFileRepo:           repository.NewClusterBackupFileRepository(),
		clusterService:                  NewClusterService(),
		clusterRepo:                     repository.NewClusterRepository(),
		taskLogService:                  NewTaskLogService(),
		clusterBackupStrategyRepository: repository.NewClusterBackupStrategyRepository(),
		backupAccountRepository:         repository.NewBackupAccountRepository(),
		msgService:                      NewMsgService(),
	}
}

func (c cLusterBackupFileService) Page(num, size int, clusterName string) (*page.Page, error) {
	cluster, err := c.clusterService.Get(clusterName)
	if err != nil {
		return nil, err
	}

	var page page.Page
	var fileDTOs []dto.ClusterBackupFile
	total, mos, err := c.clusterBackupFileRepo.Page(num, size, cluster.ID)
	if err != nil {
		return nil, err
	}
	for _, mo := range mos {
		fileDTO := new(dto.ClusterBackupFile)
		fileDTO.ClusterBackupFile = mo
		fileDTOs = append(fileDTOs, *fileDTO)
	}
	page.Total = total
	page.Items = fileDTOs
	return &page, err
}

func (c cLusterBackupFileService) Create(creation dto.ClusterBackupFileCreate) (*dto.ClusterBackupFile, error) {
	var cluster dto.Cluster
	cluster, err := c.clusterService.Get(creation.ClusterName)
	if err != nil {
		return nil, err
	}

	file := model.ClusterBackupFile{
		Name:                    creation.Name,
		ClusterBackupStrategyID: creation.ClusterBackupStrategyID,
		Folder:                  creation.Folder,
		ClusterID:               cluster.ID,
	}

	err = c.clusterBackupFileRepo.Save(&file)
	if err != nil {
		return nil, err
	}

	return &dto.ClusterBackupFile{ClusterBackupFile: file}, err
}

func (c cLusterBackupFileService) Batch(op dto.ClusterBackupFileOp) error {
	var deleteItems []model.ClusterBackupFile
	for _, item := range op.Items {
		deleteItems = append(deleteItems, model.ClusterBackupFile{
			BaseModel: common.BaseModel{},
			ID:        item.ID,
			Name:      item.Name,
		})
	}
	err := c.clusterBackupFileRepo.Batch(op.Operation, deleteItems)
	if err != nil {
		return err
	}
	return nil
}

func (c cLusterBackupFileService) Delete(name string) error {
	backupFile, err := c.clusterBackupFileRepo.Get(name)
	if err != nil {
		return err
	}
	backupAccount, err := c.backupAccountRepository.Get(backupFile.ClusterBackupStrategy.BackupAccount.Name)
	if err != nil {
		return err
	}
	vars := make(map[string]interface{})
	if err := json.Unmarshal([]byte(backupAccount.Credential), &vars); err != nil {
		return err
	}
	vars["type"] = backupAccount.Type
	vars["bucket"] = backupAccount.Bucket
	client, err := cloud_storage.NewCloudStorageClient(vars)
	if err != nil {
		return err
	}
	result, err := client.Exist(backupFile.Folder)
	if err != nil {
		return err
	}
	if result {
		_, err := client.Delete(backupFile.Folder)
		if err != nil {
			return err
		}
		return c.clusterBackupFileRepo.Delete(name)
	} else {
		return c.clusterBackupFileRepo.Delete(name)
	}
}

func (c cLusterBackupFileService) prepareBackup(creation dto.ClusterBackupFileCreate) (model.Cluster, dto.ClusterBackupFileCreate, *model.TaskLog, error) {
	isON := c.taskLogService.IsTaskOn(creation.ClusterName)
	if isON {
		return model.Cluster{}, creation, nil, errors.New("TASK_IN_EXECUTION")
	}
	cluster, err := c.clusterRepo.GetWithPreload(creation.ClusterName, []string{"SpecConf", "SpecNetwork", "SpecRuntime", "Secret", "Nodes", "Nodes.Host", "Nodes.Host.Credential"})
	if err != nil {
		return model.Cluster{}, creation, nil, err
	}

	now := time.Now()
	day := now.Format("2006-01-02-15-04")
	fileName := cluster.Name + "-" + day + ".backup.db"
	creation.Name = fileName
	creation.Folder = cluster.Name + "/" + fileName

	task, err := c.taskLogService.NewTerminalTask(cluster.ID, constant.TaskLogTypeBackup)
	if err != nil {
		return model.Cluster{}, creation, nil, err
	}
	cluster.TaskLog = *task
	cluster.CurrentTaskID = task.ID
	_ = c.clusterRepo.Save(&cluster)

	return cluster, creation, task, nil
}

func (c cLusterBackupFileService) Backup(creation dto.ClusterBackupFileCreate) error {
	cluster, preparedCreation, task, err := c.prepareBackup(creation)
	if err != nil {
		return err
	}
	go func() {
		_ = c.doBackup(cluster, preparedCreation, task)
	}()
	return nil
}

func (c cLusterBackupFileService) BackupSync(creation dto.ClusterBackupFileCreate) error {
	cluster, preparedCreation, task, err := c.prepareBackup(creation)
	if err != nil {
		return err
	}
	return c.doBackup(cluster, preparedCreation, task)
}

func (c cLusterBackupFileService) doBackup(cluster model.Cluster, creation dto.ClusterBackupFileCreate, task *model.TaskLog) error {
	writer, err := ansible.CreateAnsibleLogWriterWithId(cluster.Name, task.ID)
	if err != nil {
		logger.Log.Errorf("create ansible log failed, error: %s", err.Error())
	} else if closer, ok := writer.(io.Closer); ok {
		defer closer.Close()
	}

	defer func() {
		cluster.CurrentTaskID = ""
		_ = c.clusterRepo.Save(&cluster)
	}()

	failBackup := func(err error) error {
		_ = c.taskLogService.End(task, false, err.Error())
		_ = c.msgService.SendMsg(constant.ClusterBackup, constant.Cluster, cluster, false, map[string]string{"errMsg": err.Error()})
		return err
	}

	admCluster := adm.NewAnsibleHelper(cluster)
	p := &backup.BackupClusterPhase{
		ClusterName: cluster.Name,
		SSHConfig:   admCluster.EtcdBackupHost,
	}
	if err := p.Run(admCluster.Kobe, writer); err != nil {
		logger.Log.Errorf("run cluster backup failed, error: %s", err.Error())
		return failBackup(err)
	}

	clusterBackupStrategy, err := c.clusterBackupStrategyRepository.Get(cluster.Name)
	if err != nil {
		logger.Log.Errorf("get backup strategy failed, error: %s", err.Error())
		return failBackup(err)
	}
	backupAccount, err := c.backupAccountRepository.Get(clusterBackupStrategy.BackupAccount.Name)
	if err != nil {
		logger.Log.Errorf("get backup account failed, error: %s", err.Error())
		return failBackup(err)
	}
	vars := make(map[string]interface{})
	if err := json.Unmarshal([]byte(backupAccount.Credential), &vars); err != nil {
		logger.Log.Errorf("backup account credential json.Unmarshal failed, error: %s", err.Error())
		return failBackup(err)
	}
	vars["type"] = backupAccount.Type
	vars["bucket"] = backupAccount.Bucket
	client, err := cloud_storage.NewCloudStorageClient(vars)
	if err != nil {
		logger.Log.Errorf("cloud storage new client failed, error: %s", err.Error())
		return failBackup(err)
	}
	srcFilePath := constant.BackupDir + "/" + cluster.Name + "/" + constant.BackupFileDefaultName
	_, err = client.Upload(srcFilePath, creation.Folder)
	if err != nil {
		logger.Log.Errorf("backup file upload failed, error: %s", err.Error())
		return failBackup(err)
	}
	creation.ClusterBackupStrategyID = clusterBackupStrategy.ID
	if _, err = c.Create(creation); err != nil {
		logger.Log.Errorf("backup file create failed, error: %s", err.Error())
		return failBackup(err)
	}

	_ = c.taskLogService.End(task, true, "")
	go c.deleteBackupFile(cluster.Name)
	_ = c.msgService.SendMsg(constant.ClusterBackup, constant.Cluster, cluster, true, map[string]string{})
	return nil
}

func (c cLusterBackupFileService) Restore(restore dto.ClusterBackupFileRestore) error {
	isON := c.taskLogService.IsTaskOn(restore.ClusterName)
	if isON {
		return errors.New("TASK_IN_EXECUTION")
	}
	cluster, err := c.clusterRepo.GetWithPreload(restore.ClusterName, []string{"SpecConf", "SpecNetwork", "SpecRuntime", "Secret", "Nodes", "Nodes.Host", "Nodes.Host.Credential"})
	if err != nil {
		return err
	}

	file, err := c.clusterBackupFileRepo.Get(restore.Name)
	if err != nil {
		return err
	}
	restore.File = file
	clusterBackupStrategy, err := c.clusterBackupStrategyRepository.Get(restore.ClusterName)
	if err != nil {
		return err
	}
	backupAccount, err := c.backupAccountRepository.Get(clusterBackupStrategy.BackupAccount.Name)
	if err != nil {
		return err
	}
	restore.BackupAccount = *backupAccount

	task, err := c.taskLogService.NewTerminalTask(cluster.ID, constant.TaskLogTypeRestore)
	if err != nil {
		return err
	}
	cluster.TaskLog = *task
	cluster.CurrentTaskID = task.ID

	_ = c.clusterRepo.Save(&cluster)

	go c.doRestore(restore, &cluster)
	return nil
}

func (c cLusterBackupFileService) doRestore(restore dto.ClusterBackupFileRestore, cluster *model.Cluster) {

	writer, err := ansible.CreateAnsibleLogWriterWithId(cluster.Name, cluster.TaskLog.ID)
	if err != nil {
		logger.Log.Errorf("create ansible log failed, error: %s", err.Error())
	} else if closer, ok := writer.(io.Closer); ok {
		defer closer.Close()
	}

	vars := make(map[string]interface{})
	if err := json.Unmarshal([]byte(restore.BackupAccount.Credential), &vars); err != nil {
		logger.Log.Errorf("doRestore json.Unmarshal failed,  error: %s", err.Error())
	}
	vars["type"] = restore.BackupAccount.Type
	vars["bucket"] = restore.BackupAccount.Bucket
	client, err := cloud_storage.NewCloudStorageClient(vars)
	if err != nil {
		_ = c.taskLogService.End(&cluster.TaskLog, false, err.Error())
		cluster.CurrentTaskID = ""
		_ = c.clusterRepo.Save(cluster)
		logger.Log.Errorf("cloud storage new client failed, error: %s", err.Error())
		_ = c.msgService.SendMsg(constant.ClusterRestore, constant.Cluster, cluster, false, map[string]string{"errMsg": err.Error()})
		return
	}

	srcFilePath := restore.File.Folder
	targetPath := constant.BackupDir + "/" + cluster.Name + "/" + constant.BackupFileDefaultName
	_, err = client.Download(srcFilePath, targetPath)
	if err != nil {
		_ = c.taskLogService.End(&cluster.TaskLog, false, err.Error())
		cluster.CurrentTaskID = ""
		_ = c.clusterRepo.Save(cluster)
		logger.Log.Errorf("cloud storage download failed, error: %s", err.Error())
		_ = c.msgService.SendMsg(constant.ClusterRestore, constant.Cluster, cluster, false, map[string]string{"errMsg": err.Error()})
		return
	}

	admCluster := adm.NewAnsibleHelper(*cluster)
	p := &backup.RestoreClusterPhase{}

	err = p.Run(admCluster.Kobe, writer)
	if err != nil {
		logger.Log.Errorf("restore cluster phase run failed, error: %s", err.Error())
		_ = c.taskLogService.End(&cluster.TaskLog, false, err.Error())
		cluster.CurrentTaskID = ""
		_ = c.clusterRepo.Save(cluster)
		_ = c.msgService.SendMsg(constant.ClusterRestore, constant.Cluster, cluster, false, map[string]string{"errMsg": err.Error()})
	} else {
		_ = c.taskLogService.End(&cluster.TaskLog, true, "")
		cluster.CurrentTaskID = ""
		_ = c.clusterRepo.Save(cluster)
		_ = c.msgService.SendMsg(constant.ClusterRestore, constant.Cluster, cluster, true, map[string]string{})
	}
}

func (c cLusterBackupFileService) LocalRestore(clusterName string, file []byte) error {
	isON := c.taskLogService.IsTaskOn(clusterName)
	if isON {
		return errors.New("TASK_IN_EXECUTION")
	}
	cluster, err := c.clusterRepo.GetWithPreload(clusterName, []string{"SpecConf", "SpecNetwork", "SpecRuntime", "Secret", "Nodes", "Nodes.Host", "Nodes.Host.Credential"})
	if err != nil {
		return err
	}

	clusterPath := constant.BackupDir + "/" + clusterName
	targetPath := clusterPath + "/" + constant.BackupFileDefaultName
	if err := os.MkdirAll(clusterPath, 0755); err != nil {
		return err
	}
	if err = os.WriteFile(targetPath, file, 0644); err != nil {
		return err
	}

	task, err := c.taskLogService.NewTerminalTask(cluster.ID, constant.TaskLogTypeRestore)
	if err != nil {
		return err
	}
	cluster.TaskLog = *task
	cluster.CurrentTaskID = task.ID
	_ = c.clusterRepo.Save(&cluster)

	go c.doLocalRestore(cluster, task)
	return nil
}

func (c cLusterBackupFileService) doLocalRestore(cluster model.Cluster, task *model.TaskLog) {
	writer, err := ansible.CreateAnsibleLogWriterWithId(cluster.Name, task.ID)
	if err != nil {
		logger.Log.Errorf("create ansible log failed, error: %s", err.Error())
	} else if closer, ok := writer.(io.Closer); ok {
		defer closer.Close()
	}
	defer func() {
		cluster.CurrentTaskID = ""
		_ = c.clusterRepo.Save(&cluster)
	}()

	admCluster := adm.NewAnsibleHelper(cluster)
	p := &backup.RestoreClusterPhase{}
	err = p.Run(admCluster.Kobe, writer)
	if err != nil {
		logger.Log.Errorf("run cluster log failed, error: %s", err.Error())
		_ = c.taskLogService.End(task, false, err.Error())
		_ = c.msgService.SendMsg(constant.ClusterRestore, constant.Cluster, cluster, false, map[string]string{"errMsg": err.Error()})
	} else {
		_ = c.taskLogService.End(task, true, "")
		_ = c.msgService.SendMsg(constant.ClusterRestore, constant.Cluster, cluster, true, map[string]string{})
	}
}

func (c cLusterBackupFileService) deleteBackupFile(clusterName string) {
	clusterBackupStrategy, err := c.clusterBackupStrategyRepository.Get(clusterName)
	if err != nil {
		logger.Log.Errorf("get clusterBackupStrategy [%s]  error : %s", clusterName, err.Error())
		return
	}
	var backupFiles []model.ClusterBackupFile
	db.DB.Where("cluster_id = ?", clusterBackupStrategy.ClusterID).Order("created_at ASC").Find(&backupFiles)
	if len(backupFiles) > clusterBackupStrategy.SaveNum {
		var deleteFileNum = len(backupFiles) - clusterBackupStrategy.SaveNum
		for i := 0; i < deleteFileNum; i++ {
			logger.Log.Infof("delete backup file %s", backupFiles[i].Name)
			err := c.Delete(backupFiles[i].Name)
			if err != nil {
				logger.Log.Errorf("delete cluster [%s] backup file error : %s", clusterName, err.Error())
			}
		}
	}
}
