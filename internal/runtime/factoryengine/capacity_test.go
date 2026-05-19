package factoryengine

import (
	"context"
	"testing"

	"odin-os/internal/store/sqlite"
)

type fakeCapacityStore struct {
	activeCount int
	stages      []sqlite.FactoryStage
}

func (f *fakeCapacityStore) CountActiveFactoryRuns(ctx context.Context) (int, error) {
	return f.activeCount, nil
}

func (f *fakeCapacityStore) CountActiveFactoryDelegationsByStage(ctx context.Context, stage string) (int, error) {
	return 0, nil
}

func (f *fakeCapacityStore) GetFactoryStages(ctx context.Context, laneType string) ([]sqlite.FactoryStage, error) {
	return f.stages, nil
}

func TestCapacityGovernorAdmitsWhenUnderLimit(t *testing.T) {
	t.Parallel()
	gov := CapacityGovernor{Store: &fakeCapacityStore{activeCount: 2}, DefaultLimit: 5}
	decision, err := gov.Evaluate(context.Background(), "generic", "implementation")
	if err != nil {
		t.Fatalf("Evaluate() error = %v", err)
	}
	if decision != Admit {
		t.Fatalf("decision = %q, want admit", decision)
	}
}

func TestCapacityGovernorDefersAtLimit(t *testing.T) {
	t.Parallel()
	gov := CapacityGovernor{Store: &fakeCapacityStore{activeCount: 5}, DefaultLimit: 5}
	decision, err := gov.Evaluate(context.Background(), "generic", "implementation")
	if err != nil {
		t.Fatalf("Evaluate() error = %v", err)
	}
	if decision != Defer {
		t.Fatalf("decision = %q, want defer", decision)
	}
}
