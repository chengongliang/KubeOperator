package job

import (
	"math"
	"sync/atomic"
	"time"

	"github.com/KubeOperator/KubeOperator/pkg/db"
	"github.com/KubeOperator/KubeOperator/pkg/dto"
	"github.com/KubeOperator/KubeOperator/pkg/logger"
	"github.com/KubeOperator/KubeOperator/pkg/model"
	"github.com/KubeOperator/KubeOperator/pkg/repository"
	"github.com/KubeOperator/KubeOperator/pkg/service"
)

type ClusterBackup struct {
	cLusterBackupFileService        service.CLusterBackupFileService
	clusterBackupStrategyRepository repository.ClusterBackupStrategyRepository
	running                         int32
}

func NewClusterBackup() *ClusterBackup {
	return &ClusterBackup{
		cLusterBackupFileService:        service.NewClusterBackupFileService(),
		clusterBackupStrategyRepository: repository.NewClusterBackupStrategyRepository(),
	}
}

func (c *ClusterBackup) Run() {
	if !atomic.CompareAndSwapInt32(&c.running, 0, 1) {
		logger.Log.Warnf("previous backup cron job is still running, skip this round")
		return
	}
	defer atomic.StoreInt32(&c.running, 0)

	logger.Log.Infof("---------- start backup cron job (serial) -----------")
	clusterBackupStrategies, err := c.clusterBackupStrategyRepository.List()
	if err != nil {
		logger.Log.Errorf("list cluster backup strategies failed: %s", err.Error())
		return
	}
	for _, clusterBackupStrategy := range clusterBackupStrategies {
		if clusterBackupStrategy.Status != "ENABLE" {
			continue
		}
		var backupFiles []model.ClusterBackupFile
		db.DB.Where("cluster_id = ?", clusterBackupStrategy.ClusterID).Order("created_at ASC").Find(&backupFiles)
		if len(backupFiles) > 0 {
			lastBackupFile := backupFiles[len(backupFiles)-1]
			backupDate := lastBackupFile.CreatedAt
			now := time.Now()
			sumD := now.Sub(backupDate)
			day := int(math.Floor(sumD.Hours() / 24))
			if day < clusterBackupStrategy.Cron {
				continue
			}
		}
		var cluster model.Cluster
		db.DB.Where("id = ?", clusterBackupStrategy.ClusterID).Find(&cluster)
		if cluster.ID == "" {
			continue
		}
		logger.Log.Infof("backup cluster [%s]", cluster.Name)
		if err := c.cLusterBackupFileService.BackupSync(dto.ClusterBackupFileCreate{ClusterName: cluster.Name}); err != nil {
			logger.Log.Errorf("backup cluster [%s] error: %s", cluster.Name, err.Error())
		} else {
			logger.Log.Infof("backup cluster [%s] success", cluster.Name)
		}
	}
	logger.Log.Infof("---------- backup cron job end -----------")
}
