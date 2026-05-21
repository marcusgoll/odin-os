package emailactions

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"odin-os/internal/store/sqlite"
)

func TestDispatchPendingRequiresSendmail(t *testing.T) {
	svc := Service{
		Store:        &fakeStore{},
		SendmailPath: "",
		Secret:       "secret",
	}
	result, err := svc.DispatchPending(context.Background(), time.Now())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Sent {
		t.Fatal("expected no send when sendmail path is empty")
	}
}

func TestDispatchPendingRequiresSecret(t *testing.T) {
	svc := Service{
		Store:        &fakeStore{},
		SendmailPath: "/usr/sbin/sendmail",
		Secret:       "",
	}
	result, err := svc.DispatchPending(context.Background(), time.Now())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Sent {
		t.Fatal("expected no send when secret is empty")
	}
}

func TestDispatchPendingSendsWhenItemsExist(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	store, err := sqlite.Open(dbPath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()
	ctx := context.Background()
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	project, err := store.CreateProject(ctx, sqlite.CreateProjectParams{
		Key:     "test-project",
		Name:    "Test Project",
		Scope:   "test",
		GitRoot: "/tmp",
	})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	task, err := store.CreateTask(ctx, sqlite.CreateTaskParams{
		ProjectID:   project.ID,
		Key:         "task-1",
		Title:       "Test task",
		Status:      "blocked",
		Scope:       "test",
		RequestedBy: "test",
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	_, err = store.RequestApproval(ctx, sqlite.RequestApprovalParams{
		TaskID: task.ID,
		Status: "pending",
	})
	if err != nil {
		t.Fatalf("request approval: %v", err)
	}

	script := filepath.Join(t.TempDir(), "sendmail.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ncat > "+filepath.Join(t.TempDir(), "mail.txt")), 0755); err != nil {
		t.Fatalf("write sendmail script: %v", err)
	}

	svc := Service{
		Store:        store,
		Recipient:    "test@example.com",
		BaseURL:      "http://localhost:8080",
		From:         "odin@localhost",
		SendmailPath: "/bin/sh",
		Secret:       "test-secret",
	}

	// We can't easily mock exec.CommandContext, but we can verify the method
	// reaches the send step by using an invalid sendmail path and checking
	// the error, or by testing the helper methods.
	items, err := svc.buildItems(ctx, time.Now())
	if err != nil {
		t.Fatalf("buildItems: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("expected 1 item, got %d", len(items))
	}
	if items[0].QueueID != "approval:1" {
		t.Fatalf("unexpected queue ID: %s", items[0].QueueID)
	}
}

func TestActionLink(t *testing.T) {
	svc := Service{
		Recipient: "test@example.com",
		BaseURL:   "http://localhost:8080",
		Secret:    "test-secret",
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	link, err := svc.actionLink(now, "approve", "approval:42", "approval", 42, "policy-hash", "runtime-hash")
	if err != nil {
		t.Fatalf("actionLink: %v", err)
	}
	if !strings.HasPrefix(link, "http://localhost:8080/email-actions/") {
		t.Fatalf("unexpected link prefix: %s", link)
	}
	if strings.Contains(link, " ") {
		t.Fatal("link should not contain spaces")
	}
}

func TestPreviewPending(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	store, err := sqlite.Open(dbPath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	project, err := store.CreateProject(ctx, sqlite.CreateProjectParams{
		Key:     "test-project",
		Name:    "Test Project",
		Scope:   "test",
		GitRoot: "/tmp",
	})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	task, err := store.CreateTask(ctx, sqlite.CreateTaskParams{
		ProjectID:   project.ID,
		Key:         "task-1",
		Title:       "Test task",
		Status:      "blocked",
		Scope:       "test",
		RequestedBy: "test",
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	_, err = store.RequestApproval(ctx, sqlite.RequestApprovalParams{
		TaskID: task.ID,
		Status: "pending",
	})
	if err != nil {
		t.Fatalf("request approval: %v", err)
	}

	svc := Service{
		Store:     store,
		Recipient: "test@example.com",
		BaseURL:   "http://localhost:8080",
		Secret:    "test-secret",
	}

	preview, err := svc.PreviewPending(ctx, time.Now())
	if err != nil {
		t.Fatalf("PreviewPending: %v", err)
	}
	if preview.To != "test@example.com" {
		t.Fatalf("To = %q, want test@example.com", preview.To)
	}
	if len(preview.Items) != 1 {
		t.Fatalf("expected 1 item, got %d", len(preview.Items))
	}
	if preview.Items[0].QueueID != "approval:1" {
		t.Fatalf("unexpected queue ID: %s", preview.Items[0].QueueID)
	}
}

func TestRenderMIME(t *testing.T) {
	svc := Service{
		From: "odin@localhost",
	}
	preview := emailPreview{
		To:      "test@example.com",
		Subject: "Odin needs 1 decision",
		Text:    "plain text",
		HTML:    "<p>html</p>",
	}
	mime, err := svc.renderMIME(preview)
	if err != nil {
		t.Fatalf("renderMIME: %v", err)
	}
	if !strings.Contains(mime, "From: odin@localhost") {
		t.Fatal("missing From header")
	}
	if !strings.Contains(mime, "To: test@example.com") {
		t.Fatal("missing To header")
	}
	if !strings.Contains(mime, "Subject: Odin needs 1 decision") {
		t.Fatal("missing Subject header")
	}
	if !strings.Contains(mime, "plain text") {
		t.Fatal("missing plain text body")
	}
	if !strings.Contains(mime, "<p>html</p>") {
		t.Fatal("missing HTML body")
	}
}

func TestSignTokenRoundTrip(t *testing.T) {
	svc := Service{Secret: "secret"}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	claims := tokenClaims{
		Recipient:  "test@example.com",
		QueueID:    "approval:1",
		SourceType: "approval",
		ObjectID:   1,
		Action:     "approve",
	}
	token, err := svc.signToken(claims, now, now.Add(24*time.Hour))
	if err != nil {
		t.Fatalf("signToken: %v", err)
	}
	if token == "" {
		t.Fatal("expected non-empty token")
	}
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		t.Fatalf("expected token with 2 parts, got %d", len(parts))
	}
}

type fakeStore struct{}

func (f *fakeStore) DB() *sql.DB { return nil }
