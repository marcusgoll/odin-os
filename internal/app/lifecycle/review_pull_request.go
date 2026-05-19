package lifecycle

import (
	"context"
	"fmt"
	"io"
	"strings"

	"odin-os/internal/app/bootstrap"
	commands "odin-os/internal/cli/commands"
	"odin-os/internal/store/sqlite"
)

type pullRequestHandoffReviewDetail struct {
	Handoff sqlite.PullRequestHandoff        `json:"handoff"`
	Results []sqlite.PullRequestReviewResult `json:"results"`
}

func findPullRequestHandoff(ctx context.Context, store *sqlite.Store, handoffID int64) (sqlite.PullRequestHandoff, error) {
	handoffs, err := store.ListPullRequestHandoffs(ctx, sqlite.ListPullRequestHandoffsParams{})
	if err != nil {
		return sqlite.PullRequestHandoff{}, err
	}
	for _, handoff := range handoffs {
		if handoff.ID == handoffID {
			return handoff, nil
		}
	}
	return sqlite.PullRequestHandoff{}, fmt.Errorf("pull request handoff %d not found", handoffID)
}

func reviewEntryFromPullRequestHandoff(ctx context.Context, store *sqlite.Store, handoff sqlite.PullRequestHandoff) (reviewQueueEntry, error) {
	projectScope := ""
	if handoff.ProjectID > 0 {
		project, err := store.GetProject(ctx, handoff.ProjectID)
		if err != nil {
			return reviewQueueEntry{}, err
		}
		projectScope = project.Key
	}
	return reviewQueueEntry{
		ReviewID:       fmt.Sprintf("pull-request:%d", handoff.ID),
		QueueID:        fmt.Sprintf("pull-request:%d", handoff.ID),
		Type:           "pull_request",
		SourceType:     "pull_request",
		SourceID:       handoff.ID,
		ObjectID:       handoff.ID,
		ObjectKey:      fmt.Sprintf("pull-request-%d", handoff.ID),
		Status:         handoff.ReviewState,
		Reason:         firstNonBlank(handoff.ReviewState, "review_required"),
		Title:          handoff.Title,
		CreatedAt:      formatReviewTime(handoff.CreatedAt),
		UpdatedAt:      formatReviewTime(handoff.UpdatedAt),
		ProjectScope:   projectScope,
		Summary:        handoff.Summary,
		Source:         firstNonBlank(handoff.URL, handoff.Repo),
		Risk:           "governance",
		AllowedActions: pullRequestHandoffAllowedActions(handoff.ReviewState),
	}, nil
}

func pullRequestHandoffReviewDetailFromHandoff(ctx context.Context, store *sqlite.Store, handoff sqlite.PullRequestHandoff) (pullRequestHandoffReviewDetail, error) {
	results, err := store.ListPullRequestReviewResults(ctx, handoff.ID)
	if err != nil {
		return pullRequestHandoffReviewDetail{}, err
	}
	return pullRequestHandoffReviewDetail{Handoff: handoff, Results: results}, nil
}

func pullRequestHandoffAllowedActions(reviewState string) []string {
	switch strings.ToLower(strings.TrimSpace(reviewState)) {
	case "accepted", "rejected", "archived":
		return []string{}
	default:
		return []string{"accept", "reject", "archive"}
	}
}

func runPullRequestReview(ctx context.Context, app bootstrap.App, handoffID int64, action string, dryRun bool, jsonOutput bool, stdout io.Writer) error {
	if app.Store == nil {
		return fmt.Errorf("pull request review requires runtime store")
	}
	handoff, err := findPullRequestHandoff(ctx, app.Store, handoffID)
	if err != nil {
		return err
	}
	status := reviewActionResult(action)
	if !oneOf(status, "accepted", "rejected", "archived") {
		return fmt.Errorf("pull request action must be one of accept, reject, archive")
	}

	updated := handoff
	repeated := strings.EqualFold(strings.TrimSpace(handoff.ReviewState), status)
	if !dryRun && !repeated {
		updated, err = app.Store.UpsertPullRequestHandoff(ctx, sqlite.UpsertPullRequestHandoffParams{
			ProjectID:     handoff.ProjectID,
			Provider:      handoff.Provider,
			Repo:          handoff.Repo,
			Number:        handoff.Number,
			URL:           handoff.URL,
			State:         handoff.State,
			IssueURL:      handoff.IssueURL,
			Branch:        handoff.Branch,
			Title:         handoff.Title,
			Summary:       handoff.Summary,
			Tests:         handoff.Tests,
			Risks:         handoff.Risks,
			Blockers:      handoff.Blockers,
			SelectedRoles: handoff.SelectedRoles,
			ReviewState:   status,
		})
		if err != nil {
			return err
		}
	}

	view := struct {
		Handoff  sqlite.PullRequestHandoff `json:"handoff"`
		Decision string                    `json:"decision"`
		Status   string                    `json:"status"`
		DryRun   bool                      `json:"dry_run"`
		Repeated bool                      `json:"repeated"`
	}{
		Handoff:  updated,
		Decision: status,
		Status:   updated.ReviewState,
		DryRun:   dryRun,
		Repeated: repeated,
	}
	if jsonOutput {
		return commands.WriteJSON(stdout, view)
	}
	_, err = fmt.Fprintf(stdout, "pull_request=%d decision=%s status=%s dry_run=%t repeated=%t\n", handoffID, status, updated.ReviewState, dryRun, repeated)
	return err
}
