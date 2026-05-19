package commands

import (
	"testing"
)

func TestConsumeSnapshotJSONFlag(t *testing.T) {
	jsonOutput, args, err := consumeSnapshotJSONFlag([]string{"create", "--object-type", "pr", "--object-id", "1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if jsonOutput {
		t.Fatal("expected jsonOutput=false")
	}
	if len(args) != 5 {
		t.Fatalf("len(args) = %d, want 5", len(args))
	}

	jsonOutput, args, err = consumeSnapshotJSONFlag([]string{"list", "--json"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !jsonOutput {
		t.Fatal("expected jsonOutput=true")
	}
	if len(args) != 1 {
		t.Fatalf("len(args) = %d, want 1", len(args))
	}

	_, _, err = consumeSnapshotJSONFlag([]string{"--json=true"})
	if err == nil {
		t.Fatal("expected error for --json=true")
	}
}

func TestSnapshotUsage(t *testing.T) {
	if SnapshotUsage == "" {
		t.Fatal("SnapshotUsage should not be empty")
	}
}
