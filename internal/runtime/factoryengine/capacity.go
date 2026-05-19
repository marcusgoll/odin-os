package factoryengine

import (
	"context"
	"fmt"

	"odin-os/internal/store/sqlite"
)

type AdmissionDecision string

const (
	Admit AdmissionDecision = "admit"
	Defer AdmissionDecision = "defer"
)

type capacityStore interface {
	CountActiveFactoryRuns(ctx context.Context) (int, error)
	CountActiveFactoryDelegationsByStage(ctx context.Context, stage string) (int, error)
	GetFactoryStages(ctx context.Context, laneType string) ([]sqlite.FactoryStage, error)
}

type CapacityGovernor struct {
	Store        capacityStore
	DefaultLimit int
}

func (g *CapacityGovernor) Evaluate(ctx context.Context, laneType string, stage string) (AdmissionDecision, error) {
	stages, err := g.Store.GetFactoryStages(ctx, laneType)
	if err != nil {
		return Defer, fmt.Errorf("load stages: %w", err)
	}

	var limit int
	for _, s := range stages {
		if s.StageName == stage {
			limit = s.MaxActive
			break
		}
	}
	if limit == 0 {
		limit = g.DefaultLimit
	}

	active, err := g.Store.CountActiveFactoryRuns(ctx)
	if err != nil {
		return Defer, fmt.Errorf("count active runs: %w", err)
	}

	if active < limit {
		return Admit, nil
	}
	return Defer, nil
}
