package huginnbrowser

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

type ExtensionDriver struct {
	pool    *ConnectionPool
	connID  string
	timeout time.Duration
}

func NewExtensionDriver(pool *ConnectionPool, connID string) *ExtensionDriver {
	return &ExtensionDriver{
		pool:    pool,
		connID:  connID,
		timeout: 30 * time.Second,
	}
}

func (d *ExtensionDriver) Run(ctx context.Context, req Request) (Response, error) {
	if err := validateRequest(req); err != nil {
		return Response{}, err
	}

	pc, ok := d.pool.Get(d.connID)
	if !ok {
		return Response{}, fmt.Errorf("local_browser_offline: extension is not connected")
	}

	deadline := time.Now().Add(d.timeout)
	if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
		deadline = dl
	}
	if err := pc.Conn.SetWriteDeadline(deadline); err != nil {
		return Response{}, fmt.Errorf("extension_set_write_deadline_failed: %w", err)
	}

	// Drain any stale buffered response before sending a new request.
	select {
	case <-pc.respCh:
	default:
	}

	if err := pc.Conn.WriteJSON(req); err != nil {
		return Response{}, fmt.Errorf("extension_send_failed: %w", err)
	}

	// Wait for the read-loop to deliver a response.
	select {
	case data := <-pc.respCh:
		var resp Response
		if err := json.Unmarshal(data, &resp); err != nil {
			return Response{}, fmt.Errorf("extension_response_unmarshal_failed: %w", err)
		}
		resp.AdapterKind = "extension"
		return resp, nil
	case <-ctx.Done():
		return Response{}, fmt.Errorf("extension_receive_failed: %w", ctx.Err())
	case <-time.After(time.Until(deadline)):
		return Response{}, fmt.Errorf("extension_receive_failed: read deadline exceeded")
	}
}
