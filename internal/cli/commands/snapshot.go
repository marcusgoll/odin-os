package commands

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"odin-os/internal/core/workspaces"
	"odin-os/internal/runtime/snapshots"
	"odin-os/internal/store/sqlite"
)

const SnapshotUsage = "snapshot create --object-type <type> --object-id <id> --summary <text> [--kind manual] [--json] | snapshot show <snapshot-key> [--json] | snapshot list [--object-type <type>] [--initiative <key>] [--kind <kind>] [--limit <n>] [--json] | snapshot search <query> [--limit <n>] [--json] | snapshot feed [--limit <n>] [--initiative <key>] [--json] | snapshot annotate <snapshot-key> --type <note|tag|milestone> --content <text> [--json] | snapshot archive <snapshot-key> [--json]"

func RunSnapshot(ctx context.Context, store *sqlite.Store, args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: odin %s", SnapshotUsage)
	}
	if args[0] == "--help" || args[0] == "help" {
		_, err := fmt.Fprintf(stdout, "usage: odin %s\n", SnapshotUsage)
		return err
	}

	jsonOutput, args, err := consumeSnapshotJSONFlag(args)
	if err != nil {
		return err
	}

	svc := snapshots.Service{Store: store}
	recorder := snapshots.Recorder{Store: store}

	switch strings.ToLower(args[0]) {
	case "create":
		return runSnapshotCreate(ctx, store, recorder, args[1:], jsonOutput, stdout)
	case "show":
		return runSnapshotShow(ctx, svc, args[1:], jsonOutput, stdout)
	case "list":
		return runSnapshotList(ctx, svc, args[1:], jsonOutput, stdout)
	case "search":
		return runSnapshotSearch(ctx, svc, args[1:], jsonOutput, stdout)
	case "feed":
		return runSnapshotFeed(ctx, svc, args[1:], jsonOutput, stdout)
	case "annotate":
		return runSnapshotAnnotate(ctx, svc, args[1:], jsonOutput, stdout)
	case "archive":
		return runSnapshotArchive(ctx, svc, args[1:], jsonOutput, stdout)
	default:
		return fmt.Errorf("unknown snapshot subcommand: %q", args[0])
	}
}

func runSnapshotCreate(ctx context.Context, store *sqlite.Store, recorder snapshots.Recorder, args []string, jsonOutput bool, stdout io.Writer) error {
	options, err := parseOptionTokens(args)
	if err != nil {
		return err
	}
	objectType := strings.TrimSpace(options["object-type"])
	objectIDStr := strings.TrimSpace(options["object-id"])
	summary := strings.TrimSpace(options["summary"])
	kind := strings.TrimSpace(options["kind"])
	if kind == "" {
		kind = "manual"
	}
	if objectType == "" || objectIDStr == "" || summary == "" {
		return fmt.Errorf("usage: odin snapshot create --object-type <type> --object-id <id> --summary <text>")
	}
	objectID, err := strconv.ParseInt(objectIDStr, 10, 64)
	if err != nil || objectID <= 0 {
		return fmt.Errorf("object-id must be a positive integer")
	}

	ws, err := workspaces.Service{Store: store}.BootstrapDefaultWorkspace(ctx)
	if err != nil {
		return fmt.Errorf("bootstrap workspace: %w", err)
	}

	snapshot, err := recorder.Record(ctx, snapshots.CreateParams{
		WorkspaceID: ws.ID,
		Scope:       "workspace",
		ScopeKey:    ws.Key,
		ObjectType:  objectType,
		ObjectID:    objectID,
		ObjectKey:   fmt.Sprintf("%s-%d", objectType, objectID),
		Kind:        kind,
		TriggeredBy: "operator",
		Summary:     summary,
		CapturedAt:  time.Now().UTC(),
	})
	if err != nil {
		return err
	}
	if jsonOutput {
		return WriteJSON(stdout, snapshot)
	}
	_, err = fmt.Fprintf(stdout, "snapshot=%s object_type=%s object_id=%d kind=%s status=%s\n", snapshot.SnapshotKey, snapshot.ObjectType, snapshot.ObjectID, snapshot.Kind, snapshot.Status)
	return err
}

func runSnapshotShow(ctx context.Context, svc snapshots.Service, args []string, jsonOutput bool, stdout io.Writer) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: odin snapshot show <snapshot-key>")
	}
	key := strings.TrimSpace(args[0])
	view, err := svc.Show(ctx, key)
	if err != nil {
		return err
	}
	if jsonOutput {
		return WriteJSON(stdout, view)
	}
	_, err = fmt.Fprintf(stdout, "snapshot=%s object_type=%s object_id=%d events=%d decisions=%d annotations=%d\n", view.Snapshot.SnapshotKey, view.Snapshot.ObjectType, view.Snapshot.ObjectID, len(view.Events), len(view.Decisions), len(view.Annotations))
	return err
}

func runSnapshotList(ctx context.Context, svc snapshots.Service, args []string, jsonOutput bool, stdout io.Writer) error {
	options, err := parseOptionTokens(args)
	if err != nil {
		return err
	}
	limit, err := parseKnowledgeLimit(options["limit"])
	if err != nil {
		return err
	}
	params := sqlite.ListSnapshotsParams{
		ObjectType: strings.TrimSpace(options["object-type"]),
		Kind:       strings.TrimSpace(options["kind"]),
		Status:     strings.TrimSpace(options["status"]),
		Limit:      limit,
	}
	if idStr := strings.TrimSpace(options["object-id"]); idStr != "" {
		if id, err := strconv.ParseInt(idStr, 10, 64); err == nil {
			params.ObjectID = id
		}
	}

	results, err := svc.List(ctx, params)
	if err != nil {
		return err
	}
	if jsonOutput {
		return WriteJSON(stdout, results)
	}
	_, err = fmt.Fprintf(stdout, "snapshots=%d\n", len(results))
	for _, s := range results {
		_, err = fmt.Fprintf(stdout, "snapshot=%s object_type=%s object_id=%d kind=%s status=%s summary=%s\n", s.SnapshotKey, s.ObjectType, s.ObjectID, s.Kind, s.Status, s.Summary)
		if err != nil {
			return err
		}
	}
	return nil
}

func runSnapshotSearch(ctx context.Context, svc snapshots.Service, args []string, jsonOutput bool, stdout io.Writer) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: odin snapshot search <query>")
	}
	// First arg is the query; remaining args are key=value options
	query := strings.TrimSpace(args[0])
	options, err := parseOptionTokens(args[1:])
	if err != nil {
		return err
	}
	if query == "" {
		query = strings.TrimSpace(options["query"])
	}
	if query == "" {
		return fmt.Errorf("usage: odin snapshot search <query>")
	}
	limit, err := parseKnowledgeLimit(options["limit"])
	if err != nil {
		return err
	}
	results, err := svc.Search(ctx, query, limit)
	if err != nil {
		return err
	}
	if jsonOutput {
		return WriteJSON(stdout, results)
	}
	_, err = fmt.Fprintf(stdout, "snapshots=%d query=%q\n", len(results), query)
	for _, s := range results {
		_, err = fmt.Fprintf(stdout, "snapshot=%s object_type=%s object_id=%d summary=%s\n", s.SnapshotKey, s.ObjectType, s.ObjectID, s.Summary)
		if err != nil {
			return err
		}
	}
	return nil
}

func runSnapshotFeed(ctx context.Context, svc snapshots.Service, args []string, jsonOutput bool, stdout io.Writer) error {
	options, err := parseOptionTokens(args)
	if err != nil {
		return err
	}
	limit, err := parseKnowledgeLimit(options["limit"])
	if err != nil {
		return err
	}
	results, _, err := svc.Feed(ctx, limit, "")
	if err != nil {
		return err
	}
	if jsonOutput {
		return WriteJSON(stdout, results)
	}
	_, err = fmt.Fprintf(stdout, "snapshots=%d\n", len(results))
	for _, s := range results {
		_, err = fmt.Fprintf(stdout, "snapshot=%s object_type=%s object_id=%d kind=%s captured_at=%s summary=%s\n", s.SnapshotKey, s.ObjectType, s.ObjectID, s.Kind, s.CapturedAt.Format("2006-01-02T15:04:05Z"), s.Summary)
		if err != nil {
			return err
		}
	}
	return nil
}

func runSnapshotAnnotate(ctx context.Context, svc snapshots.Service, args []string, jsonOutput bool, stdout io.Writer) error {
	if len(args) < 1 {
		return fmt.Errorf("usage: odin snapshot annotate <snapshot-key> --type <note|tag|milestone> --content <text>")
	}
	key := strings.TrimSpace(args[0])
	options, err := parseOptionTokens(args[1:])
	if err != nil {
		return err
	}
	annotationType := strings.TrimSpace(options["type"])
	content := strings.TrimSpace(options["content"])
	if annotationType == "" || content == "" {
		return fmt.Errorf("usage: odin snapshot annotate <snapshot-key> --type <note|tag|milestone> --content <text>")
	}
	if err := svc.Annotate(ctx, key, annotationType, content, "operator"); err != nil {
		return err
	}
	if jsonOutput {
		return WriteJSON(stdout, map[string]string{"snapshot_key": key, "annotation_type": annotationType, "content": content})
	}
	_, err = fmt.Fprintf(stdout, "snapshot=%s annotated type=%s\n", key, annotationType)
	return err
}

func runSnapshotArchive(ctx context.Context, svc snapshots.Service, args []string, jsonOutput bool, stdout io.Writer) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: odin snapshot archive <snapshot-key>")
	}
	key := strings.TrimSpace(args[0])
	if err := svc.Archive(ctx, key); err != nil {
		return err
	}
	if jsonOutput {
		return WriteJSON(stdout, map[string]string{"snapshot_key": key, "status": "archived"})
	}
	_, err := fmt.Fprintf(stdout, "snapshot=%s status=archived\n", key)
	return err
}

func consumeSnapshotJSONFlag(args []string) (bool, []string, error) {
	filtered := make([]string, 0, len(args))
	var jsonOutput bool
	for _, arg := range args {
		if arg == "--json" {
			jsonOutput = true
			continue
		}
		if strings.HasPrefix(arg, "--json=") {
			return false, nil, fmt.Errorf("invalid option: %s", arg)
		}
		filtered = append(filtered, arg)
	}
	return jsonOutput, filtered, nil
}
