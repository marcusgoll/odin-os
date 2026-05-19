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
	// Phase 1: use global default limit regardless of stage.
	// Phase 2 will switch to per-stage delegation counts using factory_stages.max_active.
	limit := g.DefaultLimit
	if limit == 0 {
		limit = 5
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
