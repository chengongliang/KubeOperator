package adm

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/KubeOperator/KubeOperator/pkg/constant"
	"github.com/KubeOperator/KubeOperator/pkg/dto"
	"github.com/KubeOperator/KubeOperator/pkg/model"
	"github.com/KubeOperator/KubeOperator/pkg/service/cluster/adm/facts"
	"github.com/KubeOperator/KubeOperator/pkg/service/cluster/adm/phases"
	clusterUtil "github.com/KubeOperator/KubeOperator/pkg/util/cluster"
	"github.com/KubeOperator/KubeOperator/pkg/util/ssh"
	versionUtil "github.com/KubeOperator/KubeOperator/pkg/util/version"
)

// RuntimeMigrateConfig holds resolved parameters for rolling Docker -> containerd migration.
type RuntimeMigrateConfig struct {
	ClusterName       string
	ClusterVersion    string
	ContainerdVersion string
	Masters           []string
	Workers           []string
	MasterSSH         *ssh.Config
	MaxUnavailable    int
	DrainOptions      clusterUtil.DrainOptions
	NodeReadyTimeout  time.Duration
	NodePollInterval  time.Duration
}

// BuildRuntimeMigratePlan creates the safest node migration order:
// BackupEtcd -> Workers (batched, verifying containerd & mirrors first) -> Masters (serial 1 by 1).
func BuildRuntimeMigratePlan(cfg RuntimeMigrateConfig) []RollingStep {
	var steps []RollingStep

	steps = append(steps, RollingStep{
		TaskName: string(StepKindBackupEtcd),
		Kind:     StepKindBackupEtcd,
		Targets:  cfg.Masters,
	})

	batchSize := cfg.MaxUnavailable
	if batchSize <= 0 {
		batchSize = 1
	}
	for i := 0; i < len(cfg.Workers); i += batchSize {
		end := i + batchSize
		if end > len(cfg.Workers) {
			end = len(cfg.Workers)
		}
		batch := append([]string(nil), cfg.Workers[i:end]...)
		steps = append(steps, RollingStep{
			TaskName: fmt.Sprintf("%s:%s", StepKindMigrateWorker, strings.Join(batch, ",")),
			Kind:     StepKindMigrateWorker,
			Targets:  batch,
		})
	}

	for _, m := range cfg.Masters {
		steps = append(steps, RollingStep{
			TaskName: fmt.Sprintf("%s:%s", StepKindMigrateMaster, m),
			Kind:     StepKindMigrateMaster,
			Targets:  []string{m},
		})
	}

	return steps
}

// ExecuteRuntimeMigrate runs (or resumes) rolling Docker -> containerd migration across all nodes.
func (r *RollingRunner) ExecuteRuntimeMigrate(ctx context.Context, cfg RuntimeMigrateConfig, existingDetails []model.TaskLogDetail) ([]model.TaskLogDetail, error) {
	steps := BuildRuntimeMigratePlan(cfg)
	details := reconcileDetails(existingDetails, steps)
	r.notify(details)

	nodeTimeout := cfg.NodeReadyTimeout
	if nodeTimeout <= 0 {
		nodeTimeout = 5 * time.Minute
	}
	nodeInterval := cfg.NodePollInterval
	if nodeInterval <= 0 {
		nodeInterval = 5 * time.Second
	}

	containerdVer := cfg.ContainerdVersion
	if containerdVer == "" {
		containerdVer = "1.6.28"
	}

	for _, step := range steps {
		idx := findDetailIndex(details, step.TaskName)
		if idx >= 0 && details[idx].Status == constant.TaskLogStatusSuccess {
			r.logf("[runtime-migrate] skip already completed step %s", step.TaskName)
			continue
		}

		markDetailRunning(details, idx)
		r.notify(details)

		var stepErr error
		switch step.Kind {
		case StepKindBackupEtcd:
			stepErr = r.runBackup(RollingUpgradeConfig{
				ClusterName: cfg.ClusterName,
				Masters:     cfg.Masters,
				MasterSSH:   cfg.MasterSSH,
			})
		case StepKindMigrateWorker:
			stepErr = r.runMigrateBatch(ctx, cfg, step, containerdVer, true, nodeTimeout, nodeInterval)
		case StepKindMigrateMaster:
			stepErr = r.runMigrateBatch(ctx, cfg, step, containerdVer, false, nodeTimeout, nodeInterval)
		default:
			stepErr = fmt.Errorf("unknown runtime migrate step kind: %s", step.Kind)
		}

		if stepErr != nil {
			markDetailFailed(details, idx, stepErr.Error())
			r.notify(details)
			r.logf("[runtime-migrate] step %s FAILED (paused for recovery): %v", step.TaskName, stepErr)
			return details, stepErr
		}

		markDetailSuccess(details, idx)
		r.notify(details)
		r.logf("[runtime-migrate] step %s SUCCEEDED", step.TaskName)
	}

	return details, nil
}

func (r *RollingRunner) runMigrateBatch(
	ctx context.Context,
	cfg RuntimeMigrateConfig,
	step RollingStep,
	containerdVer string,
	drainWorkloads bool,
	nodeTimeout, nodeInterval time.Duration,
) error {
	r.logf("[runtime-migrate] migrating nodes %v from docker to containerd (%s)", step.Targets, containerdVer)

	preCordoned := make(map[string]bool, len(step.Targets))
	if r.KubeClient != nil {
		drainOpts := cfg.DrainOptions
		drainOpts.Logf = r.logf
		for _, nodeName := range step.Targets {
			prev, err := clusterUtil.CordonNodeForRolling(ctx, r.KubeClient, nodeName)
			if err != nil {
				return fmt.Errorf("cordon node %s failed: %w", nodeName, err)
			}
			preCordoned[nodeName] = prev
			if drainWorkloads {
				if err := clusterUtil.DrainNode(ctx, r.KubeClient, nodeName, drainOpts); err != nil {
					return fmt.Errorf("drain node %s failed: %w", nodeName, err)
				}
			}
		}
	}

	k := r.KobeFactory(step.Targets, map[string]string{
		facts.ContainerRuntimeFactName:  "containerd",
		facts.ContainerdVersionFactName: containerdVer,
		facts.KubeVersionFactName:       versionUtil.StripSuffix(cfg.ClusterVersion),
		"upgrade_serial":                strconv.Itoa(len(step.Targets)),
	})
	if err := phases.RunPlaybookAndGetResult(k, constant.PlaybookMigrateRuntime, "", r.Writer); err != nil {
		return err
	}

	if r.KubeClient != nil {
		for _, nodeName := range step.Targets {
			if err := clusterUtil.SetNodeCRISocketAnnotation(ctx, r.KubeClient, nodeName, clusterUtil.ContainerdCRISocket); err != nil {
				return fmt.Errorf("update cri-socket annotation on %s failed: %w", nodeName, err)
			}
			r.logf("[runtime-migrate] waiting for node %s Ready on containerd://", nodeName)
			if err := clusterUtil.WaitNodeContainerRuntime(ctx, r.KubeClient, nodeName, "containerd://", nodeTimeout, nodeInterval); err != nil {
				return fmt.Errorf("node %s did not become Ready with containerd runtime: %w", nodeName, err)
			}
			if err := clusterUtil.UncordonNodeAfterRolling(ctx, r.KubeClient, nodeName, preCordoned[nodeName]); err != nil {
				return fmt.Errorf("uncordon node %s failed: %w", nodeName, err)
			}
			if !preCordoned[nodeName] {
				r.logf("[runtime-migrate] uncordoned node %s", nodeName)
			}
		}
	}
	return nil
}

// BuildDrainOptionsFromMigrate constructs DrainOptions from dto.ClusterRuntimeMigrate.
func BuildDrainOptionsFromMigrate(req dto.ClusterRuntimeMigrate) clusterUtil.DrainOptions {
	return clusterUtil.DrainOptions{
		Timeout:            time.Duration(req.NormalizedDrainTimeoutSeconds()) * time.Second,
		IgnoreDaemonSets:   req.ShouldIgnoreDaemonSets(),
		DeleteEmptyDirData: req.ShouldDeleteEmptyDirData(),
		Force:              req.ForceDrain,
	}
}
