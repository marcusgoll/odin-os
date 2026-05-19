package httpapi

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"odin-os/internal/runtime/snapshots"
	"odin-os/internal/store/sqlite"
)

func handleSnapshotCreate(deps Dependencies) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		if deps.Store == nil {
			writeAPIError(writer, http.StatusServiceUnavailable, "store_unavailable", "store is required")
			return
		}
		var req struct {
			ObjectType  string `json:"object_type"`
			ObjectID    int64  `json:"object_id"`
			ObjectKey   string `json:"object_key"`
			Summary     string `json:"summary"`
			Kind        string `json:"kind"`
			StateJSON   string `json:"state_json,omitempty"`
			WorkspaceID int64  `json:"workspace_id"`
			Scope       string `json:"scope"`
			ScopeKey    string `json:"scope_key"`
		}
		if err := json.NewDecoder(request.Body).Decode(&req); err != nil {
			writeAPIError(writer, http.StatusBadRequest, "invalid_body", err.Error())
			return
		}
		if req.Kind == "" {
			req.Kind = "manual"
		}
		recorder := snapshots.Recorder{Store: deps.Store}
		snapshot, err := recorder.Record(request.Context(), snapshots.CreateParams{
			WorkspaceID: req.WorkspaceID,
			Scope:       req.Scope,
			ScopeKey:    req.ScopeKey,
			ObjectType:  req.ObjectType,
			ObjectID:    req.ObjectID,
			ObjectKey:   req.ObjectKey,
			Kind:        req.Kind,
			TriggeredBy: "operator",
			Summary:     req.Summary,
			StateJSON:   req.StateJSON,
		})
		if err != nil {
			writeAPIError(writer, http.StatusInternalServerError, "record_failed", err.Error())
			return
		}
		writeJSON(writer, http.StatusCreated, snapshot)
	}
}

func handleSnapshotShow(deps Dependencies) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		if deps.Store == nil {
			writeAPIError(writer, http.StatusServiceUnavailable, "store_unavailable", "store is required")
			return
		}
		key := strings.TrimSpace(request.PathValue("snapshot_key"))
		if key == "" {
			writeAPIError(writer, http.StatusBadRequest, "missing_key", "snapshot_key is required")
			return
		}
		svc := snapshots.Service{Store: deps.Store}
		view, err := svc.Show(request.Context(), key)
		if err != nil {
			writeAPIError(writer, http.StatusNotFound, "not_found", err.Error())
			return
		}
		writeJSON(writer, http.StatusOK, view)
	}
}

func handleSnapshotList(deps Dependencies) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		if deps.Store == nil {
			writeAPIError(writer, http.StatusServiceUnavailable, "store_unavailable", "store is required")
			return
		}
		query := request.URL.Query()
		limit := 20
		if l := query.Get("limit"); l != "" {
			if parsed, err := strconv.Atoi(l); err == nil && parsed > 0 {
				limit = parsed
			}
		}
		params := sqlite.ListSnapshotsParams{
			ObjectType: strings.TrimSpace(query.Get("object_type")),
			Kind:       strings.TrimSpace(query.Get("kind")),
			Status:     strings.TrimSpace(query.Get("status")),
			Limit:      limit,
		}
		if idStr := query.Get("object_id"); idStr != "" {
			if id, err := strconv.ParseInt(idStr, 10, 64); err == nil {
				params.ObjectID = id
			}
		}
		svc := snapshots.Service{Store: deps.Store}
		results, err := svc.List(request.Context(), params)
		if err != nil {
			writeAPIError(writer, http.StatusInternalServerError, "list_failed", err.Error())
			return
		}
		writeJSON(writer, http.StatusOK, results)
	}
}

func handleSnapshotSearch(deps Dependencies) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		if deps.Store == nil {
			writeAPIError(writer, http.StatusServiceUnavailable, "store_unavailable", "store is required")
			return
		}
		q := strings.TrimSpace(request.URL.Query().Get("q"))
		if q == "" {
			writeAPIError(writer, http.StatusBadRequest, "missing_query", "q is required")
			return
		}
		limit := 20
		if l := request.URL.Query().Get("limit"); l != "" {
			if parsed, err := strconv.Atoi(l); err == nil && parsed > 0 {
				limit = parsed
			}
		}
		svc := snapshots.Service{Store: deps.Store}
		results, err := svc.Search(request.Context(), q, limit)
		if err != nil {
			writeAPIError(writer, http.StatusInternalServerError, "search_failed", err.Error())
			return
		}
		writeJSON(writer, http.StatusOK, results)
	}
}

func handleSnapshotFeed(deps Dependencies) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		if deps.Store == nil {
			writeAPIError(writer, http.StatusServiceUnavailable, "store_unavailable", "store is required")
			return
		}
		limit := 20
		if l := request.URL.Query().Get("limit"); l != "" {
			if parsed, err := strconv.Atoi(l); err == nil && parsed > 0 {
				limit = parsed
			}
		}
		svc := snapshots.Service{Store: deps.Store}
		results, cursor, err := svc.Feed(request.Context(), limit, request.URL.Query().Get("cursor"))
		if err != nil {
			writeAPIError(writer, http.StatusInternalServerError, "feed_failed", err.Error())
			return
		}
		writeJSON(writer, http.StatusOK, map[string]any{
			"snapshots": results,
			"cursor":    cursor,
		})
	}
}

func handleSnapshotAnnotate(deps Dependencies) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		if deps.Store == nil {
			writeAPIError(writer, http.StatusServiceUnavailable, "store_unavailable", "store is required")
			return
		}
		key := strings.TrimSpace(request.PathValue("snapshot_key"))
		if key == "" {
			writeAPIError(writer, http.StatusBadRequest, "missing_key", "snapshot_key is required")
			return
		}
		var req struct {
			AnnotationType string `json:"annotation_type"`
			Content        string `json:"content"`
		}
		if err := json.NewDecoder(request.Body).Decode(&req); err != nil {
			writeAPIError(writer, http.StatusBadRequest, "invalid_body", err.Error())
			return
		}
		svc := snapshots.Service{Store: deps.Store}
		if err := svc.Annotate(request.Context(), key, req.AnnotationType, req.Content, "operator"); err != nil {
			writeAPIError(writer, http.StatusInternalServerError, "annotate_failed", err.Error())
			return
		}
		writeJSON(writer, http.StatusOK, map[string]string{"snapshot_key": key, "status": "annotated"})
	}
}

func handleSnapshotArchive(deps Dependencies) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		if deps.Store == nil {
			writeAPIError(writer, http.StatusServiceUnavailable, "store_unavailable", "store is required")
			return
		}
		key := strings.TrimSpace(request.PathValue("snapshot_key"))
		if key == "" {
			writeAPIError(writer, http.StatusBadRequest, "missing_key", "snapshot_key is required")
			return
		}
		svc := snapshots.Service{Store: deps.Store}
		if err := svc.Archive(request.Context(), key); err != nil {
			writeAPIError(writer, http.StatusInternalServerError, "archive_failed", err.Error())
			return
		}
		writeJSON(writer, http.StatusOK, map[string]string{"snapshot_key": key, "status": "archived"})
	}
}
