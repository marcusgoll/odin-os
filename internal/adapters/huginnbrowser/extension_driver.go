package huginnbrowser

import (
	"context"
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

	conn, ok := d.pool.Get(d.connID)
	if !ok {
		return Response{}, fmt.Errorf("local_browser_offline: extension is not connected")
	}

	deadline := time.Now().Add(d.timeout)
	if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
		deadline = dl
	}
	if err := conn.SetWriteDeadline(deadline); err != nil {
		return Response{}, fmt.Errorf("extension_set_write_deadline_failed: %w", err)
	}
	if err := conn.SetReadDeadline(deadline); err != nil {
		return Response{}, fmt.Errorf("extension_set_read_deadline_failed: %w", err)
	}

	if err := conn.WriteJSON(req); err != nil {
		return Response{}, fmt.Errorf("extension_send_failed: %w", err)
	}

	var resp Response
	if err := conn.ReadJSON(&resp); err != nil {
		return Response{}, fmt.Errorf("extension_receive_failed: %w", err)
	}

	resp.AdapterKind = "extension"
	return resp, nil
}
