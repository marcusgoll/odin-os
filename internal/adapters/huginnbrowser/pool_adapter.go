package huginnbrowser

import (
	"context"
	"fmt"
	"time"
)

// PoolAdapter selects any available extension connection from a ConnectionPool.
// It is used server-side when there is a single extension connected and the
// caller does not need to target a specific connection ID.
type PoolAdapter struct {
	pool    *ConnectionPool
	timeout time.Duration
}

func NewPoolAdapter(pool *ConnectionPool) *PoolAdapter {
	return &PoolAdapter{
		pool:    pool,
		timeout: 30 * time.Second,
	}
}

func (a *PoolAdapter) Run(ctx context.Context, req Request) (Response, error) {
	if err := validateRequest(req); err != nil {
		return Response{}, err
	}
	connID, _, ok := a.pool.Any()
	if !ok {
		return Response{}, fmt.Errorf("local_browser_offline: no extension is connected")
	}
	driver := NewExtensionDriver(a.pool, connID)
	driver.timeout = a.timeout
	return driver.Run(ctx, req)
}
