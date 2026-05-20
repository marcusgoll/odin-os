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
	conn, ok := d.pool.Get(d.connID)
	if !ok {
		return Response{}, fmt.Errorf("local_browser_offline: extension is not connected")
	}

	deadline := time.Now().Add(d.timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	conn.SetWriteDeadline(deadline)
	conn.SetReadDeadline(deadline)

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
