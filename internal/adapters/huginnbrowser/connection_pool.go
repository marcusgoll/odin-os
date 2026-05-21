package huginnbrowser

import (
	"sync"

	"github.com/gorilla/websocket"
)

type ConnectionPool struct {
	mu          sync.RWMutex
	connections map[string]*websocket.Conn
}

func NewConnectionPool() *ConnectionPool {
	return &ConnectionPool{connections: make(map[string]*websocket.Conn)}
}

func (p *ConnectionPool) Register(id string, conn *websocket.Conn) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if oldConn, exists := p.connections[id]; exists {
		oldConn.Close()
	}
	p.connections[id] = conn
}

func (p *ConnectionPool) Unregister(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.connections, id)
}

func (p *ConnectionPool) Get(id string) (*websocket.Conn, bool) {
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

func (p *ConnectionPool) Any() (string, *websocket.Conn, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	for id, conn := range p.connections {
		return id, conn, true
	}
	return "", nil, false
}
