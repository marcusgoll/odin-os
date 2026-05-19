package lifecycle

import (
	"context"
	"path/filepath"
	"testing"

	"odin-os/internal/app/bootstrap"
	"odin-os/internal/store/sqlite"
)

func TestRunPullRequestReviewRecordsSnapshot(t *testing.T) {
	ctx := context.Background()
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "odin.db"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer store.Close()
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}

	project, err := store.CreateProject(ctx, sqlite.CreateProjectParams{
		Key:           "alpha",
		Name:          "Alpha",
		Scope:         "project",
		GitRoot:       "/tmp/alpha",
		DefaultBranch: "main",
		ManifestPath:  "config/projects.yaml",
	})
	if err != nil {
		t.Fatalf("CreateProject() error = %v", err)
	}

	handoff, err := store.UpsertPullRequestHandoff(ctx, sqlite.UpsertPullRequestHandoffParams{
		ProjectID:   project.ID,
		Provider:    "github",
		Repo:        "acme/alpha",
		Number:      42,
		URL:         "https://github.com/acme/alpha/pull/42",
		State:       "open",
		Branch:      "feature-42",
		Title:       "Add feature",
		Summary:     "PR summary",
		ReviewState: "review_required",
	})
	if err != nil {
		t.Fatalf("UpsertPullRequestHandoff() error = %v", err)
	}

	app := bootstrap.App{Store: store}
	var buf osBuffer
	if err := runPullRequestReview(ctx, app, handoff.ID, "accept", false, false, &buf); err != nil {
		t.Fatalf("runPullRequestReview() error = %v", err)
	}

	snaps, err := store.ListSnapshots(ctx, sqlite.ListSnapshotsParams{ObjectType: "pull_request", ObjectID: handoff.ID})
	if err != nil {
		t.Fatalf("ListSnapshots() error = %v", err)
	}
	if len(snaps) != 1 {
		t.Fatalf("snapshots count = %d, want 1", len(snaps))
	}
	if snaps[0].Kind != "automatic" {
		t.Fatalf("snapshot kind = %q, want automatic", snaps[0].Kind)
	}
}

type osBuffer struct {
	data []byte
}

func (b *osBuffer) Write(p []byte) (n int, err error) {
	b.data = append(b.data, p...)
	return len(p), nil
}

func (b *osBuffer) String() string {
	return string(b.data)
}
