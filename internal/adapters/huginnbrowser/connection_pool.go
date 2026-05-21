package huginnbrowser

import (
	"encoding/json"
	"sync"

	"github.com/gorilla/websocket"
)

// PooledConn wraps a websocket connection with a dedicated read-loop goroutine
// that buffers one response and handles application-level ping/pong so the
// driver does not compete with the echo loop for reads.
type PooledConn struct {
	Conn   *websocket.Conn
	respCh chan []byte
	closed chan struct{}
}

func (pc *PooledConn) WaitClosed() <-chan struct{} {
	return pc.closed
}

func NewPooledConn(conn *websocket.Conn) *PooledConn {
	pc := &PooledConn{
		Conn:   conn,
		respCh: make(chan []byte, 1),
		closed: make(chan struct{}),
	}
	go pc.readLoop()
	return pc
}

func (pc *PooledConn) readLoop() {
	defer close(pc.closed)
	for {
		_, data, err := pc.Conn.ReadMessage()
		if err != nil {
			return
		}
		var msg map[string]interface{}
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}
		if action, ok := msg["action"].(string); ok && action == "ping" {
			_ = pc.Conn.WriteJSON(map[string]string{"action": "pong"})
			continue
		}
		select {
		case pc.respCh <- data:
		default:
			// Drop stale responses if buffer is full.
		}
	}
}

type ConnectionPool struct {
	mu          sync.RWMutex
	connections map[string]*PooledConn
}

func NewConnectionPool() *ConnectionPool {
	return &ConnectionPool{connections: make(map[string]*PooledConn)}
}

func (p *ConnectionPool) Register(id string, conn *websocket.Conn) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if oldConn, exists := p.connections[id]; exists {
		oldConn.Conn.Close()
	}
	pc := NewPooledConn(conn)
	p.connections[id] = pc

	// Cleanup goroutine removes this entry from the pool once the read loop exits.
	go func() {
		<-pc.closed
		p.mu.Lock()
		defer p.mu.Unlock()
		if current, ok := p.connections[id]; ok && current == pc {
			delete(p.connections, id)
		}
	}()
}

func (p *ConnectionPool) Unregister(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if pc, ok := p.connections[id]; ok {
		pc.Conn.Close()
		delete(p.connections, id)
	}
}

func (p *ConnectionPool) Get(id string) (*PooledConn, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	conn, ok := p.connections[id]
	return conn, ok
}

func (p *ConnectionPool) Count() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return len(p.connections)
}

func (p *ConnectionPool) Any() (string, *PooledConn, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	for id, conn := range p.connections {
		return id, conn, true
	}
	return "", nil, false
}
