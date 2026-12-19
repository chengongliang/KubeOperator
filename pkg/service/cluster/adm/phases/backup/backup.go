package backup

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/KubeOperator/KubeOperator/pkg/constant"
	"github.com/KubeOperator/KubeOperator/pkg/logger"
	"github.com/KubeOperator/KubeOperator/pkg/service/cluster/adm/phases"
	"github.com/KubeOperator/KubeOperator/pkg/util/kobe"
	"github.com/KubeOperator/KubeOperator/pkg/util/ssh"
)

const (
	backupCluster       = "94-backup-cluster.yml"
	remoteEtcdBackupDir = "/etc/kubernetes/backup/etcd"
)

type BackupClusterPhase struct {
	ClusterName string
	SSHConfig   *ssh.Config
}

func (backup BackupClusterPhase) Name() string {
	return "backupCluster"
}

func (backup BackupClusterPhase) Run(b kobe.Interface, writer io.Writer) error {
	if backup.ClusterName == "" || backup.SSHConfig == nil {
		return phases.RunPlaybookAndGetResult(b, backupCluster, "", writer)
	}

	// Step 1: Create and verify etcd snapshot on etcd[0] without Ansible fetch/slurp.
	if err := phases.RunPlaybookAndGetResult(b, backupCluster, "snapshot", writer); err != nil {
		return err
	}

	remotePath := filepath.ToSlash(filepath.Join(remoteEtcdBackupDir, constant.BackupFileDefaultName))
	localPath := filepath.Join(constant.BackupDir, backup.ClusterName, constant.BackupFileDefaultName)

	sshClient, err := ssh.New(backup.SSHConfig)
	if err != nil {
		_ = phases.RunPlaybookAndGetResult(b, backupCluster, "cleanup", writer)
		return fmt.Errorf("create ssh client for etcd backup download failed: %w", err)
	}

	defer func() {
		cleanupCmd := fmt.Sprintf("sudo rm -f %s %s.tmp || rm -f %s %s.tmp", remotePath, remotePath, remotePath, remotePath)
		if err := sshClient.Run(cleanupCmd); err != nil {
			logger.Log.Warnf("cleanup remote etcd snapshot via ssh failed (%v), fallback to playbook cleanup", err)
			_ = phases.RunPlaybookAndGetResult(b, backupCluster, "cleanup", writer)
		}
	}()

	start := time.Now()
	if writer != nil {
		_, _ = fmt.Fprintf(writer, "[backup] streaming etcd snapshot via SFTP from %s:%s to %s\n", backup.SSHConfig.Host, remotePath, localPath)
	}
	if err := sshClient.DownloadFile(remotePath, localPath); err != nil {
		return fmt.Errorf("download etcd snapshot via sftp failed: %w", err)
	}
	if writer != nil {
		var sizeMB float64
		if fi, statErr := os.Stat(localPath); statErr == nil {
			sizeMB = float64(fi.Size()) / (1024 * 1024)
		}
		_, _ = fmt.Fprintf(writer, "[backup] etcd snapshot downloaded successfully (%.2f MiB in %s)\n", sizeMB, time.Since(start).Round(time.Millisecond))
	}
	return nil
}
