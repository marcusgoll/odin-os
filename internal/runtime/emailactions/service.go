package emailactions

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"os/exec"
	"strings"
	"time"
)

const tokenVersion = 1

// Service dispatches approval/review emails via sendmail.
type Service struct {
	Store        storeQuerier
	Recipient    string
	BaseURL      string
	From         string
	SendmailPath string
	Secret       string
}

type storeQuerier interface {
	DB() *sql.DB
}

// DispatchResult reports what happened during a dispatch attempt.
type DispatchResult struct {
	Sent      bool
	ItemCount int
}

// PreviewResult reports what would be sent.
type PreviewResult struct {
	To      string
	Subject string
	Items   []emailItem
}

type tokenClaims struct {
	Version             int    `json:"v"`
	Recipient           string `json:"recipient"`
	QueueID             string `json:"queue_id"`
	SourceType          string `json:"source_type"`
	ObjectID            int64  `json:"object_id"`
	Action              string `json:"action"`
	Reason              string `json:"reason"`
	PolicySnapshotHash  string `json:"policy_snapshot_hash,omitempty"`
	RuntimeSnapshotHash string `json:"runtime_snapshot_hash,omitempty"`
	IssuedAt            int64  `json:"iat"`
	ExpiresAt           int64  `json:"exp"`
}

type emailItem struct {
	QueueID        string
	SourceType     string
	ObjectID       int64
	Title          string
	Status         string
	Reason         string
	AllowedActions []string
	Links          []emailLink
}

type emailLink struct {
	Action string
	Label  string
	URL    string
}

// DispatchPending queries pending approvals (and review items) and sends a
// single aggregated email if there are items and sendmail is configured.
func (s Service) DispatchPending(ctx context.Context, now time.Time) (DispatchResult, error) {
	if strings.TrimSpace(s.SendmailPath) == "" {
		return DispatchResult{}, nil
	}
	if strings.TrimSpace(s.Secret) == "" {
		return DispatchResult{}, nil
	}

	items, err := s.buildItems(ctx, now)
	if err != nil {
		return DispatchResult{}, err
	}
	if len(items) == 0 {
		return DispatchResult{}, nil
	}

	recipient := strings.TrimSpace(s.Recipient)
	if recipient == "" {
		recipient = "marcusgoll@gmail.com"
	}
	baseURL := strings.TrimRight(strings.TrimSpace(s.BaseURL), "/")
	if baseURL == "" {
		baseURL = "http://localhost"
	}

	subject := fmt.Sprintf("Odin needs %d approval/review decision(s)", len(items))
	preview := emailPreview{
		To:      recipient,
		Subject: subject,
		Items:   items,
	}
	preview.Text = renderText(preview)
	preview.HTML = renderHTML(preview)

	message, err := s.renderMIME(preview)
	if err != nil {
		return DispatchResult{}, err
	}

	if err := s.send(ctx, message); err != nil {
		return DispatchResult{}, err
	}

	return DispatchResult{Sent: true, ItemCount: len(items)}, nil
}

// PreviewPending builds the email preview without sending it.
func (s Service) PreviewPending(ctx context.Context, now time.Time) (PreviewResult, error) {
	items, err := s.buildItems(ctx, now)
	if err != nil {
		return PreviewResult{}, err
	}
	recipient := strings.TrimSpace(s.Recipient)
	if recipient == "" {
		recipient = "marcusgoll@gmail.com"
	}
	subject := fmt.Sprintf("Odin needs %d approval/review decision(s)", len(items))
	return PreviewResult{
		To:      recipient,
		Subject: subject,
		Items:   items,
	}, nil
}

func (s Service) buildItems(ctx context.Context, now time.Time) ([]emailItem, error) {
	items, err := s.pendingApprovalItems(ctx, now)
	if err != nil {
		return nil, err
	}
	reviewItems, err := s.reviewItems(ctx, now)
	if err != nil {
		return nil, err
	}
	// Deduplicate by queue ID.
	seen := make(map[string]struct{}, len(items))
	for _, it := range items {
		seen[it.QueueID] = struct{}{}
	}
	for _, it := range reviewItems {
		if _, ok := seen[it.QueueID]; ok {
			continue
		}
		items = append(items, it)
	}
	return items, nil
}

func (s Service) pendingApprovalItems(ctx context.Context, now time.Time) ([]emailItem, error) {
	db := s.Store.DB()
	rows, err := db.QueryContext(ctx, `
		SELECT a.id, a.task_id, t.title, a.status, COALESCE(t.blocked_reason, 'approval_required'), a.policy_snapshot_hash, a.runtime_snapshot_hash
		FROM approvals a
		JOIN tasks t ON t.id = a.task_id
		WHERE a.status = 'pending'
		ORDER BY a.id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []emailItem
	for rows.Next() {
		var id, taskID int64
		var title, status, reason, policyHash, runtimeHash string
		if err := rows.Scan(&id, &taskID, &title, &status, &reason, &policyHash, &runtimeHash); err != nil {
			return nil, err
		}
		item := emailItem{
			QueueID:        fmt.Sprintf("approval:%d", id),
			SourceType:     "approval",
			ObjectID:       id,
			Title:          title,
			Status:         status,
			Reason:         reason,
			AllowedActions: []string{"approve", "deny", "clarify", "open-review"},
		}
		for _, action := range item.AllowedActions {
			link, err := s.actionLink(now, action, item.QueueID, item.SourceType, item.ObjectID, policyHash, runtimeHash)
			if err != nil {
				return nil, err
			}
			item.Links = append(item.Links, emailLink{Action: action, Label: actionLabel(action), URL: link})
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s Service) reviewItems(ctx context.Context, now time.Time) ([]emailItem, error) {
	db := s.Store.DB()
	rows, err := db.QueryContext(ctx, `
		SELECT id, subject, status, scope_key
		FROM intake_items
		WHERE status IN ('review_required', 'approval_required')
		ORDER BY id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []emailItem
	for rows.Next() {
		var id int64
		var subject, status, scopeKey string
		if err := rows.Scan(&id, &subject, &status, &scopeKey); err != nil {
			return nil, err
		}
		actions := []string{"accept", "reject", "clarify", "archive"}
		if status == "approval_required" {
			actions = []string{"approve", "deny"}
		}
		item := emailItem{
			QueueID:        fmt.Sprintf("intake-review:%d", id),
			SourceType:     "intake_review",
			ObjectID:       id,
			Title:          subject,
			Status:         status,
			AllowedActions: actions,
		}
		supported := supportedReviewActions(item)
		if len(supported) == 0 {
			supported = []string{"open-review"}
		}
		for _, action := range supported {
			link, err := s.actionLink(now, action, item.QueueID, item.SourceType, item.ObjectID, "", "")
			if err != nil {
				return nil, err
			}
			item.Links = append(item.Links, emailLink{Action: action, Label: actionLabel(action), URL: link})
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func supportedReviewActions(item emailItem) []string {
	if item.SourceType != "intake_review" || item.Status != "review_required" {
		return []string{"open-review"}
	}
	var actions []string
	for _, action := range item.AllowedActions {
		switch action {
		case "reject", "clarify", "archive":
			actions = append(actions, action)
		}
	}
	actions = append(actions, "open-review")
	return actions
}

func (s Service) actionLink(now time.Time, action, queueID, sourceType string, objectID int64, policyHash, runtimeHash string) (string, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(s.BaseURL), "/")
	if baseURL == "" {
		baseURL = "http://localhost"
	}
	claims := tokenClaims{
		Recipient:           strings.TrimSpace(s.Recipient),
		QueueID:             queueID,
		SourceType:          sourceType,
		ObjectID:            objectID,
		Action:              action,
		Reason:              "email action",
		PolicySnapshotHash:  policyHash,
		RuntimeSnapshotHash: runtimeHash,
	}
	token, err := s.signToken(claims, now, now.Add(24*time.Hour))
	if err != nil {
		return "", err
	}
	if action == "open-review" {
		return baseURL + "/email-actions/open/" + url.PathEscape(token), nil
	}
	return baseURL + "/email-actions/" + url.PathEscape(token), nil
}

func (s Service) signToken(claims tokenClaims, issuedAt, expiresAt time.Time) (string, error) {
	secret := strings.TrimSpace(s.Secret)
	if secret == "" {
		return "", fmt.Errorf("email action signing secret is required")
	}
	claims.Version = tokenVersion
	claims.Recipient = strings.TrimSpace(claims.Recipient)
	claims.QueueID = strings.TrimSpace(claims.QueueID)
	claims.SourceType = strings.TrimSpace(claims.SourceType)
	claims.Action = strings.ToLower(strings.TrimSpace(claims.Action))
	claims.Reason = strings.TrimSpace(claims.Reason)
	claims.IssuedAt = issuedAt.UTC().Unix()
	claims.ExpiresAt = expiresAt.UTC().Unix()
	if claims.Recipient == "" || claims.QueueID == "" || claims.SourceType == "" || claims.ObjectID <= 0 || claims.Action == "" {
		return "", fmt.Errorf("email action token is incomplete")
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	encodedPayload := base64.RawURLEncoding.EncodeToString(payload)
	signature := s.tokenSignature(encodedPayload)
	return encodedPayload + "." + signature, nil
}

func (s Service) tokenSignature(encodedPayload string) string {
	mac := hmac.New(sha256.New, []byte(s.Secret))
	_, _ = mac.Write([]byte(encodedPayload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (s Service) renderMIME(preview emailPreview) (string, error) {
	from := strings.TrimSpace(s.From)
	if from == "" {
		from = "odin-os@localhost"
	}
	for _, value := range []string{from, preview.To, preview.Subject} {
		if strings.ContainsAny(value, "\r\n") {
			return "", fmt.Errorf("email header contains newline")
		}
	}
	boundary := "odin-email-actions"
	var b strings.Builder
	b.WriteString("From: ")
	b.WriteString(from)
	b.WriteString("\r\nTo: ")
	b.WriteString(preview.To)
	b.WriteString("\r\nSubject: ")
	b.WriteString(preview.Subject)
	b.WriteString("\r\nMIME-Version: 1.0\r\nContent-Type: multipart/alternative; boundary=\"")
	b.WriteString(boundary)
	b.WriteString("\"\r\n\r\n--")
	b.WriteString(boundary)
	b.WriteString("\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n")
	b.WriteString(preview.Text)
	b.WriteString("\r\n--")
	b.WriteString(boundary)
	b.WriteString("\r\nContent-Type: text/html; charset=utf-8\r\n\r\n")
	b.WriteString(preview.HTML)
	b.WriteString("\r\n--")
	b.WriteString(boundary)
	b.WriteString("--\r\n")
	return b.String(), nil
}

func (s Service) send(ctx context.Context, message string) error {
	path := strings.TrimSpace(s.SendmailPath)
	if path == "" {
		return fmt.Errorf("email action sendmail path is not configured")
	}
	if strings.ContainsAny(path, "\r\n") {
		return fmt.Errorf("email action sendmail path is invalid")
	}
	cmd := exec.CommandContext(ctx, path, "-t", "-i")
	cmd.Stdin = strings.NewReader(message)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("sendmail failed: %w: %s", err, strings.TrimSpace(string(output)))
	}
	return nil
}

type emailPreview struct {
	To      string
	Subject string
	Text    string
	HTML    string
	Items   []emailItem
}

func renderText(preview emailPreview) string {
	var b strings.Builder
	b.WriteString(preview.Subject)
	b.WriteString("\n\n")
	for _, item := range preview.Items {
		b.WriteString(item.QueueID)
		b.WriteString(" ")
		b.WriteString(firstNonEmpty(item.Title, item.SourceType))
		b.WriteString(" status=")
		b.WriteString(item.Status)
		b.WriteString("\n")
		for _, link := range item.Links {
			b.WriteString("- ")
			b.WriteString(link.Label)
			b.WriteString(": ")
			b.WriteString(link.URL)
			b.WriteString("\n")
		}
		b.WriteString("Fallback: odin review show ")
		b.WriteString(item.QueueID)
		b.WriteString("\n\n")
	}
	return b.String()
}

func renderHTML(preview emailPreview) string {
	var b strings.Builder
	b.WriteString("<!doctype html><html><body>")
	b.WriteString("<h1>")
	b.WriteString(html.EscapeString(preview.Subject))
	b.WriteString("</h1>")
	for _, item := range preview.Items {
		b.WriteString("<section><h2>")
		b.WriteString(html.EscapeString(firstNonEmpty(item.Title, item.QueueID)))
		b.WriteString("</h2><p>")
		b.WriteString(html.EscapeString(item.QueueID + " status=" + item.Status))
		if item.Reason != "" {
			b.WriteString(" reason=")
			b.WriteString(html.EscapeString(item.Reason))
		}
		b.WriteString("</p><p>")
		for _, link := range item.Links {
			b.WriteString("<a href=\"")
			b.WriteString(html.EscapeString(link.URL))
			b.WriteString("\">")
			b.WriteString(html.EscapeString(link.Label))
			b.WriteString("</a> ")
		}
		b.WriteString("</p><p>Fallback: <code>odin review show ")
		b.WriteString(html.EscapeString(item.QueueID))
		b.WriteString("</code></p></section>")
	}
	b.WriteString("</body></html>")
	return b.String()
}

func actionLabel(action string) string {
	switch action {
	case "approve":
		return "Approve"
	case "deny":
		return "Deny"
	case "reject":
		return "Reject"
	case "clarify":
		return "Clarify"
	case "archive":
		return "Archive"
	case "open-review":
		return "Open review"
	default:
		return strings.Title(strings.ReplaceAll(action, "-", " "))
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
