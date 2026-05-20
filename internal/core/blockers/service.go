package blockers

import (
	"context"
	"fmt"

	"odin-os/internal/store/sqlite"
)

type Service struct {
	Store *sqlite.Store
}

type CreateBlockerParams struct {
	TaskID            int64
	AuthorCompanionID *int64
	Summary           string
	Details           string
}

type ResolveBlockerParams struct {
	ID                    int64
	ResolvedByCompanionID *int64
}

func (s Service) CreateBlocker(ctx context.Context, params CreateBlockerParams) (sqlite.TaskBlocker, error) {
	if s.Store == nil {
		return sqlite.TaskBlocker{}, fmt.Errorf("blocker store is required")
	}
	if _, err := s.Store.GetTask(ctx, params.TaskID); err != nil {
		return sqlite.TaskBlocker{}, fmt.Errorf("task not found: %w", err)
	}
	return s.Store.CreateTaskBlocker(ctx, sqlite.CreateTaskBlockerParams{
		TaskID:            params.TaskID,
		AuthorCompanionID: params.AuthorCompanionID,
		Summary:           params.Summary,
		Details:           params.Details,
	})
}

func (s Service) ResolveBlocker(ctx context.Context, params ResolveBlockerParams) (sqlite.TaskBlocker, error) {
	if s.Store == nil {
		return sqlite.TaskBlocker{}, fmt.Errorf("blocker store is required")
	}
	return s.Store.ResolveTaskBlocker(ctx, sqlite.ResolveTaskBlockerParams{
		BlockerID:             params.ID,
		ResolvedByCompanionID: params.ResolvedByCompanionID,
	})
}

type ListBlockersParams struct {
	TaskID int64
	Limit  int
	Offset int
}

func (s Service) ListBlockers(ctx context.Context, params ListBlockersParams) ([]sqlite.TaskBlocker, error) {
	if s.Store == nil {
		return nil, fmt.Errorf("blocker store is required")
	}
	return s.Store.ListTaskBlockers(ctx, sqlite.ListTaskBlockersParams{
		TaskID: params.TaskID,
		Limit:  params.Limit,
		Offset: params.Offset,
	})
}
