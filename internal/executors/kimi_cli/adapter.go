package kimi_cli

import (
	"time"

	"odin-os/internal/executors/contract"
)

func NewHeadless() contract.Executor {
	return contract.NewStaticExecutor(
		"kimi_cli_headless",
		contract.ExecutorClassPlanBackedCLI,
		contract.HealthReport{Status: contract.HealthStatusHealthy, CheckedAt: time.Now().UTC()},
		contract.Capabilities{
			SupportsResume:       true,
			SupportsCancel:       true,
			SupportsTools:        true,
			SupportsHeadlessPlan: true,
			TaskKinds: []contract.TaskKind{
				contract.TaskKindGeneral,
				contract.TaskKindPlan,
				contract.TaskKindBuild,
				contract.TaskKindReview,
				contract.TaskKindQA,
				contract.TaskKindResearch,
			},
			Scopes: []string{"global", "odin-core", "project", "new-project"},
		},
	)
}
