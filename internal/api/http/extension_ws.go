package httpapi

import (
	"crypto/subtle"
	"net/http"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"odin-os/internal/adapters/huginnbrowser"
)

var upgrader = websocket.Upgrader{
	// SECURITY: Tailscale provides network-layer auth, so origin checks are
	// intentionally permissive. The API key provides the actual auth gate.
	CheckOrigin: func(r *http.Request) bool { return true },
}

type extensionWSHandler struct {
	apiKey string
	pool   *huginnbrowser.ConnectionPool
}

func newExtensionWSHandler(apiKey string) *extensionWSHandler {
	return &extensionWSHandler{apiKey: apiKey, pool: huginnbrowser.NewConnectionPool()}
}

func NewExtensionWSHandlerWithPool(apiKey string, pool *huginnbrowser.ConnectionPool) *extensionWSHandler {
	return &extensionWSHandler{apiKey: apiKey, pool: pool}
}

func (h *extensionWSHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	key := r.Header.Get("X-Extension-Key")
	if key == "" {
		key = r.URL.Query().Get("key")
	}
	if subtle.ConstantTimeCompare([]byte(key), []byte(h.apiKey)) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	connID := uuid.New().String()
	h.pool.Register(connID, conn)
	defer h.pool.Unregister(connID)

	// Block until the connection is closed. The PooledConn read-loop goroutine
	// handles application-level pings and buffers responses for the driver.
	pc, ok := h.pool.Get(connID)
	if ok {
		<-pc.WaitClosed()
	}
}
