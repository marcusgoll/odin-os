package comments

import (
	"context"
	"fmt"

	"odin-os/internal/store/sqlite"
)

type Service struct {
	Store *sqlite.Store
}

type CreateCommentParams struct {
	TaskID            int64
	AuthorCompanionID *int64
	Body              string
}

func (s Service) CreateComment(ctx context.Context, params CreateCommentParams) (sqlite.TaskComment, error) {
	if s.Store == nil {
		return sqlite.TaskComment{}, fmt.Errorf("comment store is required")
	}

	task, err := s.Store.GetTask(ctx, params.TaskID)
	if err != nil {
		return sqlite.TaskComment{}, fmt.Errorf("task not found: %w", err)
	}

	comment, err := s.Store.CreateTaskComment(ctx, sqlite.CreateTaskCommentParams{
		TaskID:            params.TaskID,
		AuthorCompanionID: params.AuthorCompanionID,
		Body:              params.Body,
	})
	if err != nil {
		return sqlite.TaskComment{}, err
	}

	workspaceID := int64(0)
	if task.WorkspaceID != nil {
		workspaceID = *task.WorkspaceID
	}
	for _, key := range ParseMentions(params.Body) {
		companion, err := s.Store.GetCompanionByKey(ctx, workspaceID, key)
		if err != nil {
			continue // skip invalid mentions
		}
		_, _ = s.Store.CreateTaskCommentMention(ctx, sqlite.CreateTaskCommentMentionParams{
			CommentID:            comment.ID,
			MentionedCompanionID: companion.ID,
		})
	}

	return comment, nil
}

type ListCommentsParams struct {
	TaskID int64
	Limit  int
	Offset int
}

func (s Service) ListComments(ctx context.Context, params ListCommentsParams) ([]sqlite.TaskComment, error) {
	if s.Store == nil {
		return nil, fmt.Errorf("comment store is required")
	}
	return s.Store.ListTaskComments(ctx, sqlite.ListTaskCommentsParams{
		TaskID: params.TaskID,
		Limit:  params.Limit,
		Offset: params.Offset,
	})
}
