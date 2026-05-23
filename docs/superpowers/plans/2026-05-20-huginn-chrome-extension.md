# Browser Control Extension Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use `superpowers:subagent-driven-development` for task-by-task execution or `superpowers:executing-plans` for inline execution. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build a Chrome extension that connects odin-os to the user's local Chrome browser, plus an MCP server for LLM CLI integration.

**Source of Truth:** `docs/superpowers/specs/2026-05-20-huginn-chrome-extension-design.md`

**Architecture:** Extend the existing HuginnBrowser adapter with a new `ExtensionDriver` that sends commands over WebSocket to a Chrome extension. Add a WebSocket handler to the existing HTTP server. Build an MCP stdio transport that calls odin-os HTTP APIs.

**Tech Stack:** Go 1.25, `github.com/gorilla/websocket`, vanilla JS (Chrome Extension Manifest V3), MCP JSON-RPC over stdio.

**Verification Strategy:** Unit tests for Go backend (adapter, WS handler, MCP server). Manual + Playwright integration tests for the Chrome extension. E2E test verifying local task flow end-to-end.

**Approval Source:** User-approved design spec via interactive brainstorming session, with grill-with-docs resolutions applied.

---

## Grill Resolutions

The plan was stress-tested against `CONTEXT.md`, `docs/contracts/browser-session-handoff.md`, `docs/contracts/huginn-browser-plugin.md`, and `docs/adr/0001-canonical-authority.md`. The following resolutions were adopted:

| Conflict | Resolution |
|---|---|
| **Approval Bypass** | Mutations (`click`, `type`, `submit`) still require an odin-os Approval Request. The side panel surfaces Approve/Reject buttons. Only the approved, immutable payload reaches the content script over WebSocket. Read-only actions flow directly. |
| **Canonical Authority** | `ConnectionPool` is explicitly disposable transport cache. All authoritative state (tasks, evidence, approvals) remains in SQLite. |
| **Hidden Automation** | Content script shows a visible page overlay during execution (`🔵 Odin: [action] — [Stop]`). Extension badge shows a blue dot. Actions use human-like pacing (200-500ms delays). |
| **Profile Encryption** | Local Chrome profile (cookies, storage, credentials) NEVER leaves the local machine. Only evidence artifacts flow back to odin-os. Session/profile encryption applies only to the remote agent browser. |
| **MCP Authority** | MCP server is a thin bridge over odin-os HTTP APIs. It does not own tool semantics or policy. Long-term: register browser capabilities in the Capability Gateway. |
| **Branding** | User-facing surface: `browser-control`. Internal adapter: `huginnbrowser` (unchanged). |

---

## File Map

- **Create:** `internal/adapters/huginnbrowser/extension_driver.go`
  - Responsibility: `ExtensionDriver` implementing `Adapter` interface over WebSocket
  - Used by: `internal/executors/browser/service.go`

- **Create:** `internal/adapters/huginnbrowser/extension_driver_test.go`
  - Covers: ExtensionDriver command serialization, timeout, error translation

- **Create:** `internal/adapters/huginnbrowser/connection_pool.go`
  - Responsibility: In-memory registry of active extension WebSocket connections
  - Used by: `extension_driver.go`, `internal/api/http/extension_ws.go`

- **Create:** `internal/api/http/extension_ws.go`
  - Responsibility: HTTP handler that upgrades to WebSocket, authenticates, and registers connections
  - Used by: `internal/api/http/operational.go`

- **Create:** `internal/api/http/extension_ws_test.go`
  - Covers: WebSocket handshake, auth rejection, message round-trip

- **Create:** `internal/transports/mcp/stdio_server.go`
  - Responsibility: MCP JSON-RPC server over stdio with browser tool definitions
  - Used by: `internal/cli/commands/mcp.go`

- **Create:** `internal/transports/mcp/stdio_server_test.go`
  - Covers: Tool listing, tool invocation, error handling

- **Create:** `internal/cli/commands/mcp.go`
  - Responsibility: `odin mcp serve` CLI command parsing and dispatch
  - Used by: `internal/app/lifecycle/run.go`

- **Create:** `extensions/browser-control/manifest.json`
  - Responsibility: Chrome Extension Manifest V3

- **Create:** `extensions/browser-control/background.js`
  - Responsibility: Service worker — WebSocket client, heartbeat, reconnect, message routing

- **Create:** `extensions/browser-control/content.js`
  - Responsibility: Content script — DOM action handlers (click, type, navigate, extract, screenshot)

- **Create:** `extensions/browser-control/sidepanel.html`
  - Responsibility: Side panel markup

- **Create:** `extensions/browser-control/sidepanel.js`
  - Responsibility: Side panel logic — polling, UI rendering, context-aware actions

- **Create:** `extensions/browser-control/styles.css`
  - Responsibility: Side panel styles

- **Create:** `extensions/browser-control/README.md`
  - Responsibility: Extension setup and development instructions

- **Modify:** `internal/adapters/huginnbrowser/adapter.go`
  - Current responsibility: Adapter interface + `SelectAdapterFromEnv`
  - Planned change: Add `ExtensionDriver` to adapter selection when `ODIN_BROWSER_ADAPTER=extension` or when target is `local`

- **Modify:** `internal/executors/browser/service.go`
  - Current responsibility: Browser executor service
  - Planned change: Add `Target` field to `ReadOnlyTask` and `WorkEvidenceTask`; route to appropriate adapter

- **Modify:** `internal/executors/browser/service_test.go`
  - Current responsibility: Browser executor tests
  - Planned change: Add tests for target-based routing

- **Modify:** `internal/cli/commands/browser.go`
  - Current responsibility: `BrowserCommand` struct and `ParseBrowser`
  - Planned change: Add `--target` flag

- **Modify:** `internal/app/lifecycle/browser.go`
  - Current responsibility: Browser lifecycle dispatch
  - Planned change: Wire `Target` from CLI into task structs

- **Modify:** `internal/api/http/operational.go`
  - Current responsibility: HTTP handler registration
  - Planned change: Register `/ws/extension` handler

- **Modify:** `internal/app/lifecycle/run.go`
  - Current responsibility: Top-level CLI dispatch
  - Planned change: Add `case "mcp":` dispatch

- **Modify:** `go.mod` / `go.sum`
  - Planned change: Add `github.com/gorilla/websocket`

---

## Task 1: Browser Target Field and Routing

**Purpose:** Enable odin-os to distinguish between local and remote browser targets when creating tasks.

**Files:**
- Modify: `internal/cli/commands/browser.go`
- Modify: `internal/executors/browser/service.go`
- Modify: `internal/app/lifecycle/browser.go`
- Modify: `internal/executors/browser/service_test.go`

**Acceptance Criteria:**
- [ ] `BrowserCommand` has a `Target` field parsed from `--target` flag
- [ ] `ReadOnlyTask` and `WorkEvidenceTask` have a `Target` field
- [ ] Executor routes `target=local` to ExtensionDriver and `target=remote` to LiveAdapter
- [ ] Default target is `remote` when not specified
- [ ] Existing tests pass; new tests cover routing logic

- [ ] **Step 1: Write the failing test**

Add to `internal/executors/browser/service_test.go`:

```go
func TestServiceRunRoutesByTarget(t *testing.T) {
    t.Parallel()
    store := openBrowserTestStore(t)
    localAdapter := &recordingAdapter{name: "local"}
    remoteAdapter := &recordingAdapter{name: "remote"}

    svc := &Service{
        Store:   store,
        Adapter: remoteAdapter,
        LocalAdapter: localAdapter,
    }

    // When target is remote, uses remote adapter
    _, err := svc.Run(context.Background(), ReadOnlyTask{Target: "remote", URLs: []string{"https://example.com"}})
    require.NoError(t, err)
    require.Equal(t, "remote", remoteAdapter.lastRequest.Target)

    // When target is local, uses local adapter
    _, err = svc.Run(context.Background(), ReadOnlyTask{Target: "local", URLs: []string{"https://example.com"}})
    require.NoError(t, err)
    require.Equal(t, "local", localAdapter.lastRequest.Target)
}
```

- [ ] **Step 2: Run the narrow test and confirm failure**

Run:

```bash
cd /home/orchestrator/repos/github/marcusgoll/odin-os && go test ./internal/executors/browser/... -run TestServiceRunRoutesByTarget -count=1 -v
```

Expected:

```text
FAIL: Service has no LocalAdapter field; ReadOnlyTask has no Target field
```

- [ ] **Step 3: Implement the minimal change**

Modify `internal/executors/browser/service.go`:

```go
type ReadOnlyTask struct {
    // ... existing fields ...
    Target string // "local" or "remote" (default "remote")
}

type WorkEvidenceTask struct {
    // ... existing fields ...
    Target string // "local" or "remote" (default "remote")
}

type Service struct {
    Store          *sqlite.Store
    Adapter        huginnbrowser.Adapter // remote/default
    LocalAdapter   huginnbrowser.Adapter // extension-driven local browser
    MutationDriver MutationDriver
}
```

In `Run`, select adapter by `task.Target`.

Modify `internal/cli/commands/browser.go` to add `--target` flag.

Modify `internal/app/lifecycle/browser.go` to pass `Target` into task structs.

- [ ] **Step 4: Run the narrow test and confirm pass**

Run:

```bash
cd /home/orchestrator/repos/github/marcusgoll/odin-os && go test ./internal/executors/browser/... -run TestServiceRunRoutesByTarget -count=1 -v
```

Expected:

```text
PASS
```

- [ ] **Step 5: Run broader relevant checks**

Run:

```bash
cd /home/orchestrator/repos/github/marcusgoll/odin-os && go test ./internal/executors/browser/... -count=1 -v
```

Expected:

```text
PASS (all existing tests still pass)
```

- [ ] **Step 6: Commit**

```bash
cd /home/orchestrator/repos/github/marcusgoll/odin-os && git add -A
cd /home/orchestrator/repos/github/marcusgoll/odin-os && git commit -m "feat: add browser target field and task routing"
```

---

## Task 2: WebSocket Handler and Connection Registry

**Purpose:** Accept and manage persistent WebSocket connections from the Chrome extension.

**Files:**
- Create: `internal/adapters/huginnbrowser/connection_pool.go`
- Create: `internal/api/http/extension_ws.go`
- Create: `internal/api/http/extension_ws_test.go`
- Modify: `internal/api/http/operational.go`
- Modify: `go.mod`

**Acceptance Criteria:**
- [ ] Extension can connect via WebSocket to `/ws/extension`
- [ ] Connection is authenticated via `X-Extension-Key` header (same pattern as admin token)
- [ ] Connection registry tracks active sockets keyed by connection ID
- [ ] Disconnect removes socket from registry
- [ ] odin-os can send JSON messages to a specific connection and read responses

- [ ] **Step 1: Write the failing test**

Create `internal/api/http/extension_ws_test.go`:

```go
package http

import (
    "net/http"
    "net/http/httptest"
    "strings"
    "testing"

    "github.com/gorilla/websocket"
    "github.com/stretchr/testify/require"
)

func TestExtensionWSAuthRejectsMissingKey(t *testing.T) {
    t.Parallel()
    handler := newExtensionWSHandler("expected-key")
    srv := httptest.NewServer(handler)
    defer srv.Close()

    wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/extension"
    _, resp, err := websocket.DefaultDialer.Dial(wsURL, nil)
    require.Error(t, err)
    require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
}

func TestExtensionWSRoundTrip(t *testing.T) {
    t.Parallel()
    pool := huginnbrowser.NewConnectionPool()
    handler := NewExtensionWSHandlerWithPool("expected-key", pool)
    srv := httptest.NewServer(handler)
    defer srv.Close()

    wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/extension"
    headers := http.Header{}
    headers.Set("X-Extension-Key", "expected-key")
    conn, _, err := websocket.DefaultDialer.Dial(wsURL, headers)
    require.NoError(t, err)
    defer conn.Close()

    // Verify connection is registered
    require.Equal(t, 1, pool.Count())

    // Server sends a command; client echoes it back
    cmd := map[string]string{"action": "ping"}
    err = conn.WriteJSON(cmd)
    require.NoError(t, err)

    var resp map[string]string
    err = conn.ReadJSON(&resp)
    require.NoError(t, err)
    require.Equal(t, "pong", resp["action"])
}
```

- [ ] **Step 2: Run the narrow test and confirm failure**

Run:

```bash
cd /home/orchestrator/repos/github/marcusgoll/odin-os && go test ./internal/api/http/... -run TestExtensionWS -count=1 -v
```

Expected:

```text
FAIL: package does not compile — undefined: huginnbrowser.NewConnectionPool, newExtensionWSHandler
```

- [ ] **Step 3: Implement the minimal change**

Add dependency:

```bash
cd /home/orchestrator/repos/github/marcusgoll/odin-os && go get github.com/gorilla/websocket
```

Create `internal/adapters/huginnbrowser/connection_pool.go`:

```go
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
```

Create `internal/api/http/extension_ws.go`:

```go
package http

import (
    "crypto/subtle"
    "net/http"
    "github.com/google/uuid"
    "github.com/gorilla/websocket"
    "odin-os/internal/adapters/huginnbrowser"
)

var upgrader = websocket.Upgrader{
    CheckOrigin: func(r *http.Request) bool { return true }, // Tailscale handles auth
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

    connID := uuid.New().String() // or crypto/rand-based ID
    h.pool.Register(connID, conn)
    defer h.pool.Unregister(connID)

    // Simple echo loop for now; ExtensionDriver will manage structured messaging
    for {
        var msg map[string]interface{}
        if err := conn.ReadJSON(&msg); err != nil {
            break
        }
        if err := conn.WriteJSON(msg); err != nil {
            break
        }
    }
}
```

Register in `internal/api/http/operational.go`:

```go
func NewOperationalHandler(deps Dependencies) http.Handler {
    mux := http.NewServeMux()
    // ... existing routes ...
    extWS := newExtensionWSHandler(deps.AdminToken) // reuse admin token as extension key for now
    mux.HandleFunc("/ws/extension", extWS.ServeHTTP)
    // ...
}
```

- [ ] **Step 4: Run the narrow test and confirm pass**

Run:

```bash
cd /home/orchestrator/repos/github/marcusgoll/odin-os && go test ./internal/api/http/... -run TestExtensionWS -count=1 -v
```

Expected:

```text
PASS
```

- [ ] **Step 5: Run broader relevant checks**

Run:

```bash
cd /home/orchestrator/repos/github/marcusgoll/odin-os && go test ./internal/api/http/... -count=1 -v
```

Expected:

```text
PASS
```

- [ ] **Step 6: Commit**

```bash
cd /home/orchestrator/repos/github/marcusgoll/odin-os && git add -A
cd /home/orchestrator/repos/github/marcusgoll/odin-os && git commit -m "feat: extension websocket handler and connection registry"
```

---

## Task 3: ExtensionDriver

**Purpose:** Implement the Adapter interface over WebSocket so odin-os can command the local browser through the extension.

**Files:**
- Create: `internal/adapters/huginnbrowser/extension_driver.go`
- Create: `internal/adapters/huginnbrowser/extension_driver_test.go`
- Modify: `internal/adapters/huginnbrowser/adapter.go`

**Acceptance Criteria:**
- [ ] `ExtensionDriver` implements `Adapter` (`Run(context.Context, Request) (Response, error)`)
- [ ] Serializes `Request` to JSON, sends over WebSocket via connection pool
- [ ] Reads JSON `Response` back with timeout
- [ ] Returns appropriate errors when extension is offline
- [ ] Added to adapter selection logic

- [ ] **Step 1: Write the failing test**

Create `internal/adapters/huginnbrowser/extension_driver_test.go`:

```go
package huginnbrowser

import (
    "context"
    "testing"
    "time"

    "github.com/stretchr/testify/require"
)

func TestExtensionDriverRunSendsRequestAndReturnsResponse(t *testing.T) {
    t.Parallel()
    pool := NewConnectionPool()

    // Mock a connected extension
    _, clientConn := newMockWebSocketPair(t)
    pool.Register("test-conn", clientConn)

    driver := NewExtensionDriver(pool, "test-conn")
    req := Request{Objective: "scrape page", StartURLs: []string{"https://example.com"}}

    // Run in goroutine because driver blocks waiting for response
    ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
    defer cancel()

    go func() {
        // Simulate extension reading request and sending response
        var received Request
        err := clientConn.ReadJSON(&received)
        require.NoError(t, err)
        require.Equal(t, "scrape page", received.Objective)

        resp := Response{Status: "success", AdapterKind: "extension"}
        err = clientConn.WriteJSON(resp)
        require.NoError(t, err)
    }()

    resp, err := driver.Run(ctx, req)
    require.NoError(t, err)
    require.Equal(t, "success", resp.Status)
    require.Equal(t, "extension", resp.AdapterKind)
}

func TestExtensionDriverRunReturnsErrorWhenOffline(t *testing.T) {
    t.Parallel()
    pool := NewConnectionPool()
    driver := NewExtensionDriver(pool, "missing-conn")

    ctx := context.Background()
    _, err := driver.Run(ctx, Request{Objective: "test"})
    require.Error(t, err)
    require.Contains(t, err.Error(), "local_browser_offline")
}
```

- [ ] **Step 2: Run the narrow test and confirm failure**

Run:

```bash
cd /home/orchestrator/repos/github/marcusgoll/odin-os && go test ./internal/adapters/huginnbrowser/... -run TestExtensionDriver -count=1 -v
```

Expected:

```text
FAIL: NewExtensionDriver undefined
```

- [ ] **Step 3: Implement the minimal change**

Create `internal/adapters/huginnbrowser/extension_driver.go`:

```go
package huginnbrowser

import (
    "context"
    "encoding/json"
    "fmt"
    "time"

    "github.com/gorilla/websocket"
)

type ExtensionDriver struct {
    pool   *ConnectionPool
    connID string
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
```

Modify `internal/adapters/huginnbrowser/adapter.go` to expose `SelectAdapter` with target support:

```go
func SelectAdapter(target string, deps AdapterDeps) Adapter {
    switch target {
    case "local":
        if deps.ExtensionDriver != nil {
            return deps.ExtensionDriver
        }
        return &StubAdapter{}
    case "remote", "":
        if os.Getenv("ODIN_BROWSER_ADAPTER") == "live" || os.Getenv("ODIN_BROWSER_ADAPTER") == "huginn_live" {
            return NewLiveAdapter()
        }
        return &StubAdapter{}
    default:
        return &StubAdapter{}
    }
}
```

- [ ] **Step 4: Run the narrow test and confirm pass**

Run:

```bash
cd /home/orchestrator/repos/github/marcusgoll/odin-os && go test ./internal/adapters/huginnbrowser/... -run TestExtensionDriver -count=1 -v
```

Expected:

```text
PASS
```

- [ ] **Step 5: Run broader relevant checks**

Run:

```bash
cd /home/orchestrator/repos/github/marcusgoll/odin-os && go test ./internal/adapters/huginnbrowser/... -count=1 -v
```

Expected:

```text
PASS
```

- [ ] **Step 6: Commit**

```bash
cd /home/orchestrator/repos/github/marcusgoll/odin-os && git add -A
cd /home/orchestrator/repos/github/marcusgoll/odin-os && git commit -m "feat: ExtensionDriver for local browser over websocket"
```

---

## Task 4: Chrome Extension Core

**Purpose:** Build the extension manifest, background worker, and content script.

**Files:**
- Create: `extensions/browser-control/manifest.json`
- Create: `extensions/browser-control/background.js`
- Create: `extensions/browser-control/content.js`
- Create: `extensions/browser-control/README.md`

**Acceptance Criteria:**
- [ ] Manifest V3 with `sidePanel`, `scripting`, `tabs`, `storage`, `host` permissions
- [ ] Background worker connects WebSocket to odin-os on startup
- [ ] Heartbeat ping every 10s, reconnect with exponential backoff
- [ ] Content script handles: `navigate`, `click`, `type`, `scroll`, `extract`, `screenshot`, `getDom`
- [ ] Message passing works: background → content script → background

- [ ] **Step 1: Write the failing test**

Create `extensions/browser-control/test/background.test.js` (JSDOM-based):

```javascript
const { jest } = require('@jest/globals');

describe('Background Worker', () => {
    test('reconnects with exponential backoff', () => {
        const worker = new BackgroundWorker();
        worker.disconnect();
        expect(worker.reconnectDelay).toBe(1000);
        worker.disconnect();
        expect(worker.reconnectDelay).toBe(2000);
        worker.disconnect();
        expect(worker.reconnectDelay).toBe(4000);
    });
});
```

*Note: Jest setup is deferred to a follow-up task. Manual testing in `chrome://extensions` is the verification path for this task.*

- [ ] **Step 2: Run the narrow test and confirm failure**

Run:

```bash
cd /home/orchestrator/repos/github/marcusgoll/odin-os/extensions/browser-control && npm test
```

Expected:

```text
FAIL: no test script defined
```

- [ ] **Step 3: Implement the minimal change**

Create `extensions/browser-control/manifest.json`:

```json
{
  "manifest_version": 3,
  "name": "Odin Browser Control",
  "version": "1.0.0",
  "description": "Connects your Chrome browser to odin-os for agentic browsing",
  "permissions": ["tabs", "activeTab", "scripting", "storage"],
  "host_permissions": ["http://*/*", "https://*/*"],
  "background": {
    "service_worker": "background.js"
  },
  "content_scripts": [
    {
      "matches": ["http://*/*", "https://*/*"],
      "js": ["content.js"],
      "run_at": "document_idle"
    }
  ],
  "side_panel": {
    "default_path": "sidepanel.html"
  },
  "action": {
    "default_title": "Open Huginn Side Panel"
  }
}
```

Create `extensions/browser-control/background.js`:

```javascript
const WS_URL = 'wss://odin-os.tailnet:8080/ws/extension'; // configurable via storage
const API_KEY = '<set-during-setup>';
const HEARTBEAT_INTERVAL = 10000;
const RECONNECT_BASE = 1000;
const RECONNECT_MAX = 30000;

let ws = null;
let reconnectDelay = RECONNECT_BASE;
let heartbeatTimer = null;

function connect() {
    if (ws) return;
    ws = new WebSocket(WS_URL);
    ws.onopen = () => {
        reconnectDelay = RECONNECT_BASE;
        startHeartbeat();
    };
    ws.onmessage = async (event) => {
        const msg = JSON.parse(event.data);
        const result = await handleCommand(msg);
        ws.send(JSON.stringify(result));
    };
    ws.onclose = () => {
        stopHeartbeat();
        ws = null;
        scheduleReconnect();
    };
    ws.onerror = () => {
        ws.close();
    };
}

function startHeartbeat() {
    heartbeatTimer = setInterval(() => {
        if (ws && ws.readyState === WebSocket.OPEN) {
            ws.send(JSON.stringify({action: 'ping'}));
        }
    }, HEARTBEAT_INTERVAL);
}

function stopHeartbeat() {
    clearInterval(heartbeatTimer);
}

function scheduleReconnect() {
    setTimeout(() => {
        reconnectDelay = Math.min(reconnectDelay * 2, RECONNECT_MAX);
        connect();
    }, reconnectDelay);
}

async function handleCommand(msg) {
    const tab = await getActiveTab();
    if (!tab) return {status: 'error', error: 'no_active_tab'};

    try {
        const result = await chrome.tabs.sendMessage(tab.id, msg);
        return result;
    } catch (err) {
        return {status: 'error', error: err.message};
    }
}

async function getActiveTab() {
    const tabs = await chrome.tabs.query({active: true, currentWindow: true});
    return tabs[0];
}

chrome.runtime.onStartup.addListener(connect);
chrome.runtime.onInstalled.addListener(connect);
connect();
```

Create `extensions/browser-control/content.js`:

```javascript
chrome.runtime.onMessage.addListener((request, sender, sendResponse) => {
    (async () => {
        const result = await executeAction(request);
        sendResponse(result);
    })();
    return true; // async
});

async function executeAction(req) {
    switch (req.action) {
        case 'navigate':
            window.location.href = req.url;
            return {status: 'success'};
        case 'click':
            const el = document.querySelector(req.selector);
            if (!el) return {status: 'error', error: 'element_not_found'};
            el.click();
            return {status: 'success', text: el.innerText};
        case 'type':
            const input = document.querySelector(req.selector);
            if (!input) return {status: 'error', error: 'element_not_found'};
            input.focus();
            input.value = req.text;
            input.dispatchEvent(new Event('input', {bubbles: true}));
            return {status: 'success'};
        case 'scroll':
            window.scrollTo(req.x || 0, req.y || 0);
            return {status: 'success'};
        case 'extract':
            return {status: 'success', data: extractData(req.query)};
        case 'getDom':
            return {status: 'success', dom: document.documentElement.outerHTML};
        case 'screenshot':
            // Screenshots are handled by background via chrome.tabs.captureVisibleTab
            return {status: 'error', error: 'use_background_for_screenshot'};
        default:
            return {status: 'error', error: 'unknown_action'};
    }
}

function extractData(query) {
    if (query === 'text') return document.body.innerText;
    if (query === 'title') return document.title;
    if (query === 'links') return Array.from(document.querySelectorAll('a')).map(a => ({href: a.href, text: a.innerText}));
    return null;
}
```

- [ ] **Step 4: Run the narrow test and confirm pass**

Load extension manually in Chrome:
1. Open `chrome://extensions/`
2. Enable Developer mode
3. Click "Load unpacked"
4. Select `extensions/browser-control/`
5. Verify service worker is active in extension details

- [ ] **Step 5: Run broader relevant checks**

Verify no console errors in service worker. Open DevTools for service worker and check for connection errors (expected if odin-os WS handler is not running yet).

- [ ] **Step 6: Commit**

```bash
cd /home/orchestrator/repos/github/marcusgoll/odin-os && git add extensions/browser-control/
cd /home/orchestrator/repos/github/marcusgoll/odin-os && git commit -m "feat: chrome extension manifest, background worker, and content script"
```

---

## Task 5: Chrome Extension Side Panel

**Purpose:** Build the unified dual-view side panel UI.

**Files:**
- Create: `extensions/browser-control/sidepanel.html`
- Create: `extensions/browser-control/sidepanel.js`
- Create: `extensions/browser-control/styles.css`

**Acceptance Criteria:**
- [ ] Side panel opens via Chrome Side Panel API
- [ ] Shows local browser section (page title, URL, quick actions, task status)
- [ ] Shows remote agent section (screenshot thumbnail, queue, status)
- [ ] Polls odin-os API every 3s for remote status
- [ ] Context-aware action buttons change based on page type

- [ ] **Step 1: Write the failing test**

Manual test plan (no automated test for UI in this task):

```text
1. Open Chrome Side Panel for Huginn extension
2. Verify layout shows LOCAL BROWSER and REMOTE AGENT sections
3. Navigate to a form page; verify "Auto-fill" and "Submit" buttons appear
4. Navigate to a job board; verify "Fill Form" button appears
```

- [ ] **Step 2: Run the narrow test and confirm failure**

Load extension. Side panel shows blank or default Chrome error because files don't exist yet.

- [ ] **Step 3: Implement the minimal change**

Create `extensions/browser-control/styles.css`:

```css
body {
  font-family: system-ui, -apple-system, sans-serif;
  margin: 0;
  padding: 0;
  font-size: 13px;
  background: #1a1a2e;
  color: #e0e0e0;
}
.header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 10px 12px;
  border-bottom: 1px solid #333;
  background: #0f0f1a;
}
.status-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  display: inline-block;
  margin-right: 6px;
}
.status-connected { background: #5cdb7a; }
.status-idle { background: #ff9f43; }
.status-disconnected { background: #ff6b6b; }
.section {
  padding: 12px;
  border-bottom: 1px solid #333;
}
.label {
  font-size: 10px;
  text-transform: uppercase;
  letter-spacing: 0.5px;
  color: #888;
  margin-bottom: 8px;
}
.page-title {
  font-weight: 600;
  margin-bottom: 4px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.page-url {
  font-size: 11px;
  color: #888;
  margin-bottom: 10px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.actions {
  display: flex;
  gap: 6px;
  flex-wrap: wrap;
  margin-bottom: 10px;
}
button {
  background: #2a2a4a;
  border: 1px solid #444;
  color: #e0e0e0;
  padding: 5px 10px;
  border-radius: 4px;
  cursor: pointer;
  font-size: 11px;
}
button:hover {
  background: #3a3a5a;
}
.task-card {
  background: #1a2a1a;
  border: 1px solid #2a4a2a;
  border-radius: 6px;
  padding: 8px;
}
.task-status {
  font-size: 11px;
  color: #5cdb7a;
  margin-bottom: 4px;
}
.screenshot-thumb {
  background: #1a1a2a;
  border: 1px solid #333;
  border-radius: 6px;
  height: 90px;
  display: flex;
  align-items: center;
  justify-content: center;
  color: #666;
  font-size: 12px;
  margin-bottom: 10px;
}
```

Create `extensions/browser-control/sidepanel.html`:

```html
<!DOCTYPE html>
<html>
<head>
  <meta charset="UTF-8">
  <link rel="stylesheet" href="styles.css">
</head>
<body>
  <div class="header">
    <span>🐦 Odin</span>
    <span id="connection-status"><span class="status-dot status-disconnected"></span>Disconnected</span>
  </div>

  <div class="section">
    <div class="label">Local Browser</div>
    <div class="page-title" id="page-title">—</div>
    <div class="page-url" id="page-url">—</div>
    <div class="actions" id="local-actions">
      <button data-action="screenshot">📸 Screenshot</button>
      <button data-action="extract">📄 Extract</button>
    </div>
    <div class="task-card" id="local-task" style="display:none;">
      <div class="task-status" id="local-task-status">No active task</div>
      <div style="font-size:11px;color:#aaa;" id="local-task-detail"></div>
    </div>
  </div>

  <div class="section">
    <div style="display:flex;justify-content:space-between;align-items:center;">
      <div class="label">Remote Agent</div>
      <span style="font-size:10px;color:#888;" id="remote-status">homelab ● idle</span>
    </div>
    <div class="screenshot-thumb" id="remote-screenshot">[No screenshot]</div>
    <div style="font-size:12px;font-weight:600;margin-bottom:6px;">Queue (<span id="queue-count">0</span>)</div>
    <div style="font-size:11px;color:#888;margin-bottom:10px;" id="queue-status">No pending tasks</div>
    <div class="actions">
      <button id="btn-add-task">➕ Add Task</button>
      <button id="btn-history">📜 History</button>
    </div>
  </div>

  <script src="sidepanel.js"></script>
</body>
</html>
```

Create `extensions/browser-control/sidepanel.js`:

```javascript
const API_BASE = 'https://odin-os.tailnet:8080'; // configurable
const POLL_INTERVAL = 3000;

let currentTab = null;

async function init() {
    updateConnectionStatus('disconnected');
    await refreshLocalContext();
    await pollRemoteStatus();
    setInterval(pollRemoteStatus, POLL_INTERVAL);

    chrome.tabs.onActivated.addListener(refreshLocalContext);
    chrome.tabs.onUpdated.addListener((tabId, changeInfo, tab) => {
        if (tab.active && changeInfo.status === 'complete') refreshLocalContext();
    });

    document.getElementById('local-actions').addEventListener('click', onLocalAction);
    document.getElementById('btn-add-task').addEventListener('click', () => {
        const url = prompt('Task URL:');
        if (url) createTask(url, 'remote');
    });
}

async function refreshLocalContext() {
    const tabs = await chrome.tabs.query({active: true, currentWindow: true});
    currentTab = tabs[0];
    if (!currentTab) return;

    document.getElementById('page-title').textContent = currentTab.title || '—';
    document.getElementById('page-url').textContent = currentTab.url || '—';

    const actions = document.getElementById('local-actions');
    actions.innerHTML = '';

    const pageType = detectPageType(currentTab.url);
    const buttons = getActionsForPageType(pageType);
    buttons.forEach(btn => {
        const el = document.createElement('button');
        el.textContent = btn.label;
        el.dataset.action = btn.action;
        actions.appendChild(el);
    });
}

function detectPageType(url) {
    if (!url) return 'generic';
    if (url.includes('linkedin.com/jobs')) return 'job';
    if (url.includes('indeed.com')) return 'job';
    // simplistic; expand as needed
    return 'generic';
}

function getActionsForPageType(type) {
    const defaults = [{label: '📸 Screenshot', action: 'screenshot'}, {label: '📄 Extract', action: 'extract'}];
    if (type === 'job') return [{label: '📝 Fill Form', action: 'fill_form'}, ...defaults];
    return defaults;
}

async function onLocalAction(e) {
    const action = e.target.dataset.action;
    if (!action) return;
    await createTask(currentTab.url, 'local', action);
}

async function createTask(url, target, intent) {
    try {
        const resp = await fetch(`${API_BASE}/api/v1/tasks`, {
            method: 'POST',
            headers: {'Content-Type': 'application/json'},
            body: JSON.stringify({type: 'browser', target, intent, url})
        });
        if (!resp.ok) throw new Error(await resp.text());
        showTaskStatus('Queued', `${intent} on ${target}`);
    } catch (err) {
        showTaskStatus('Error', err.message);
    }
}

function showTaskStatus(status, detail) {
    document.getElementById('local-task').style.display = 'block';
    document.getElementById('local-task-status').textContent = status;
    document.getElementById('local-task-detail').textContent = detail;
}

async function pollRemoteStatus() {
    try {
        const resp = await fetch(`${API_BASE}/api/v1/browser/status`);
        if (!resp.ok) return;
        const data = await resp.json();
        document.getElementById('queue-count').textContent = data.queueCount || 0;
        document.getElementById('queue-status').textContent = data.queueCount ? `${data.queueCount} pending` : 'No pending tasks';
        updateConnectionStatus('connected');
    } catch {
        updateConnectionStatus('disconnected');
    }
}

function updateConnectionStatus(state) {
    const el = document.getElementById('connection-status');
    const map = {
        connected: {cls: 'status-connected', text: 'Connected'},
        disconnected: {cls: 'status-disconnected', text: 'Disconnected'}
    };
    const info = map[state] || map.disconnected;
    el.innerHTML = `<span class="status-dot ${info.cls}"></span>${info.text}`;
}

init();
```

- [ ] **Step 4: Run the narrow test and confirm pass**

Load extension, open side panel. Verify:
- Layout renders with LOCAL BROWSER and REMOTE AGENT sections
- Navigate to linkedin.com/jobs — "Fill Form" button appears
- Connection status shows red (expected if server not running)

- [ ] **Step 5: Run broader relevant checks**

Verify no console errors in side panel DevTools.

- [ ] **Step 6: Commit**

```bash
cd /home/orchestrator/repos/github/marcusgoll/odin-os && git add extensions/browser-control/
cd /home/orchestrator/repos/github/marcusgoll/odin-os && git commit -m "feat: chrome extension side panel with dual-view UI"
```

---

## Task 6: MCP Stdio Server

**Purpose:** Enable LLM CLI sessions to control the browser via MCP tools.

**Files:**
- Create: `internal/transports/mcp/stdio_server.go`
- Create: `internal/transports/mcp/stdio_server_test.go`
- Create: `internal/cli/commands/mcp.go`
- Modify: `internal/app/lifecycle/run.go`

**Acceptance Criteria:**
- [ ] `odin mcp serve` starts an MCP stdio server
- [ ] Server responds to `initialize`, `tools/list`, `tools/call` JSON-RPC requests
- [ ] Browser tools: `browser_navigate`, `browser_screenshot`, `browser_click`, `browser_type`, `browser_extract`, `browser_get_dom`, `browser_execute_task`
- [ ] Tools default to `target: "remote"`
- [ ] Server calls odin-os HTTP API and returns structured results

- [ ] **Step 1: Write the failing test**

Create `internal/transports/mcp/stdio_server_test.go`:

```go
package mcp

import (
    "bufio"
    "encoding/json"
    "strings"
    "testing"

    "github.com/stretchr/testify/require"
)

func TestStdioServerInitialize(t *testing.T) {
    t.Parallel()
    srv := NewStdioServer("fake-api-key", "http://localhost:8080")
    in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}\n`)
    out := &strings.Builder{}

    err := srv.RunOnce(in, out)
    require.NoError(t, err)

    var resp map[string]interface{}
    err = json.Unmarshal([]byte(strings.TrimSpace(out.String())), &resp)
    require.NoError(t, err)
    require.Equal(t, float64(1), resp["id"])
    require.NotNil(t, resp["result"])
}

func TestStdioServerListTools(t *testing.T) {
    t.Parallel()
    srv := NewStdioServer("fake-api-key", "http://localhost:8080")
    in := strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}\n`)
    out := &strings.Builder{}

    err := srv.RunOnce(in, out)
    require.NoError(t, err)

    var resp map[string]interface{}
    err = json.Unmarshal([]byte(strings.TrimSpace(out.String())), &resp)
    require.NoError(t, err)

    result := resp["result"].(map[string]interface{})
    tools := result["tools"].([]interface{})
    require.GreaterOrEqual(t, len(tools), 7) // at least our browser tools
}
```

- [ ] **Step 2: Run the narrow test and confirm failure**

Run:

```bash
cd /home/orchestrator/repos/github/marcusgoll/odin-os && go test ./internal/transports/mcp/... -run TestStdioServer -count=1 -v
```

Expected:

```text
FAIL: NewStdioServer undefined
```

- [ ] **Step 3: Implement the minimal change**

Create `internal/transports/mcp/stdio_server.go`:

```go
package mcp

import (
    "bufio"
    "bytes"
    "context"
    "encoding/json"
    "fmt"
    "io"
    "net/http"
    "time"
)

type StdioServer struct {
    apiKey  string
    apiBase string
    client  *http.Client
}

func NewStdioServer(apiKey, apiBase string) *StdioServer {
    return &StdioServer{
        apiKey:  apiKey,
        apiBase: apiBase,
        client:  &http.Client{Timeout: 30 * time.Second},
    }
}

func (s *StdioServer) Run(stdin io.Reader, stdout io.Writer) error {
    scanner := bufio.NewScanner(stdin)
    for scanner.Scan() {
        if err := s.handleLine(scanner.Bytes(), stdout); err != nil {
            return err
        }
    }
    return scanner.Err()
}

func (s *StdioServer) RunOnce(stdin io.Reader, stdout io.Writer) error {
    scanner := bufio.NewScanner(stdin)
    if !scanner.Scan() {
        return fmt.Errorf("no input")
    }
    return s.handleLine(scanner.Bytes(), stdout)
}

func (s *StdioServer) handleLine(line []byte, stdout io.Writer) error {
    var req JSONRPCRequest
    if err := json.Unmarshal(line, &req); err != nil {
        return s.writeError(stdout, nil, -32700, "Parse error")
    }

    var result interface{}
    var err error

    switch req.Method {
    case "initialize":
        result = map[string]string{"protocolVersion": "2024-11-05"}
    case "tools/list":
        result = s.listTools()
    case "tools/call":
        result, err = s.callTool(req.Params)
    default:
        return s.writeError(stdout, req.ID, -32601, "Method not found")
    }

    if err != nil {
        return s.writeError(stdout, req.ID, -32603, err.Error())
    }

    resp := JSONRPCResponse{JSONRPC: "2.0", ID: req.ID, Result: result}
    data, _ := json.Marshal(resp)
    _, err = fmt.Fprintln(stdout, string(data))
    return err
}

func (s *StdioServer) listTools() map[string]interface{} {
    tools := []map[string]interface{}{
        toolDef("browser_navigate", "Navigate to a URL", map[string]interface{}{
            "url": map[string]string{"type": "string", "description": "URL to navigate to"},
            "target": map[string]string{"type": "string", "enum": "local,remote", "default": "remote"},
        }),
        toolDef("browser_screenshot", "Take a screenshot", map[string]interface{}{
            "target": map[string]string{"type": "string", "enum": "local,remote", "default": "remote"},
            "fullPage": map[string]string{"type": "boolean", "default": "false"},
        }),
        toolDef("browser_click", "Click an element", map[string]interface{}{
            "selector": map[string]string{"type": "string"},
            "target": map[string]string{"type": "string", "enum": "local,remote", "default": "remote"},
        }),
        toolDef("browser_type", "Type text into an input", map[string]interface{}{
            "selector": map[string]string{"type": "string"},
            "text": map[string]string{"type": "string"},
            "target": map[string]string{"type": "string", "enum": "local,remote", "default": "remote"},
        }),
        toolDef("browser_extract", "Extract data from the page", map[string]interface{}{
            "query": map[string]string{"type": "string"},
            "target": map[string]string{"type": "string", "enum": "local,remote", "default": "remote"},
        }),
        toolDef("browser_get_dom", "Get the page DOM", map[string]interface{}{
            "target": map[string]string{"type": "string", "enum": "local,remote", "default": "remote"},
        }),
        toolDef("browser_execute_task", "Execute a high-level browser task", map[string]interface{}{
            "intent": map[string]string{"type": "string"},
            "url": map[string]string{"type": "string"},
            "target": map[string]string{"type": "string", "enum": "local,remote", "default": "remote"},
        }),
    }
    return map[string]interface{}{"tools": tools}
}

func toolDef(name, description string, params map[string]interface{}) map[string]interface{} {
    schema := map[string]interface{}{
        "type":       "object",
        "properties": params,
        "required":   requiredKeys(params),
    }
    return map[string]interface{}{
        "name":        name,
        "description": description,
        "inputSchema": schema,
    }
}

func requiredKeys(m map[string]interface{}) []string {
    keys := make([]string, 0, len(m))
    for k := range m {
        keys = append(keys, k)
    }
    return keys
}

func (s *StdioServer) callTool(params map[string]interface{}) (interface{}, error) {
    name := params["name"].(string)
    args := params["arguments"].(map[string]interface{})

    // Map to odin-os API call
    target := "remote"
    if t, ok := args["target"].(string); ok && t != "" {
        target = t
    }

    reqBody := map[string]interface{}{
        "type":   "browser",
        "target": target,
        "intent": name,
    }
    if url, ok := args["url"].(string); ok {
        reqBody["url"] = url
    }

    data, _ := json.Marshal(reqBody)
    req, _ := http.NewRequest("POST", s.apiBase+"/api/v1/tasks", bytes.NewReader(data))
    req.Header.Set("Content-Type", "application/json")
    req.Header.Set("Authorization", "Bearer "+s.apiKey)

    resp, err := s.client.Do(req)
    if err != nil {
        return nil, err
    }
    defer resp.Body.Close()

    var result map[string]interface{}
    if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
        return nil, err
    }
    // First iteration: returns task creation response. LLM can poll browser_list_tasks for completion.
    return map[string]interface{}{"content": []map[string]string{{"type": "text", "text": fmt.Sprintf("%v", result)}}}, nil
}

func (s *StdioServer) writeError(w io.Writer, id interface{}, code int, message string) error {
    resp := JSONRPCResponse{JSONRPC: "2.0", ID: id, Error: &JSONRPCError{Code: code, Message: message}}
    data, _ := json.Marshal(resp)
    _, err := fmt.Fprintln(w, string(data))
    return err
}

type JSONRPCRequest struct {
    JSONRPC string                 `json:"jsonrpc"`
    ID      interface{}            `json:"id"`
    Method  string                 `json:"method"`
    Params  map[string]interface{} `json:"params"`
}

type JSONRPCResponse struct {
    JSONRPC string         `json:"jsonrpc"`
    ID      interface{}    `json:"id,omitempty"`
    Result  interface{}    `json:"result,omitempty"`
    Error   *JSONRPCError  `json:"error,omitempty"`
}

type JSONRPCError struct {
    Code    int    `json:"code"`
    Message string `json:"message"`
}
```

Create `internal/cli/commands/mcp.go`:

```go
package commands

import (
    "context"
    "fmt"
    "io"
    "os"

    "odin-os/internal/transports/mcp"
)

type MCPCommand struct {
    Name string
    Args []string
}

func ParseMCP(args []string) (MCPCommand, error) {
    if len(args) == 0 {
        return MCPCommand{}, fmt.Errorf("usage: odin mcp serve")
    }
    return MCPCommand{Name: args[0], Args: args[1:]}, nil
}

func RunMCP(ctx context.Context, apiKey, apiBase string, args []string, stdout io.Writer) error {
    cmd, err := ParseMCP(args)
    if err != nil {
        return err
    }
    switch cmd.Name {
    case "serve":
        srv := mcp.NewStdioServer(apiKey, apiBase)
        return srv.Run(os.Stdin, stdout)
    default:
        return fmt.Errorf("unknown mcp command: %s", cmd.Name)
    }
}
```

Modify `internal/app/lifecycle/run.go`:

```go
case "mcp":
    apiBase := "http://localhost" + cfg.Service.HTTPAddr
    if !strings.HasPrefix(apiBase, "http://") && !strings.HasPrefix(apiBase, "https://") {
        apiBase = "http://" + strings.TrimPrefix(apiBase, "http://")
    }
    return commands.RunMCP(ctx, cfg.AdminToken, apiBase, args[1:], stdout)
```

*Note: Verify `cfg` has `APIBaseURL` or equivalent; if not, construct from `cfg.Host` and `cfg.Port`.*

- [ ] **Step 4: Run the narrow test and confirm pass**

Run:

```bash
cd /home/orchestrator/repos/github/marcusgoll/odin-os && go test ./internal/transports/mcp/... -run TestStdioServer -count=1 -v
```

Expected:

```text
PASS
```

- [ ] **Step 5: Run broader relevant checks**

Run:

```bash
cd /home/orchestrator/repos/github/marcusgoll/odin-os && go test ./internal/transports/mcp/... -count=1 -v
```

Expected:

```text
PASS
```

- [ ] **Step 6: Commit**

```bash
cd /home/orchestrator/repos/github/marcusgoll/odin-os && git add -A
cd /home/orchestrator/repos/github/marcusgoll/odin-os && git commit -m "feat: MCP stdio server for LLM browser control"
```

---

## Task 7: E2E Integration Verification

**Purpose:** Verify the local browser task flow works end-to-end and remote browser tasks remain unaffected.

**Files:**
- Create: `tests/integration/browser_extension_integration_test.go`

**Acceptance Criteria:**
- [ ] Local task created via API routes through ExtensionDriver to mock WebSocket connection
- [ ] Remote task still uses LiveAdapter/StubAdapter path (regression)
- [ ] Disconnection during task marks task as interrupted
- [ ] Evidence is stored in SQLite for both local and remote tasks

- [ ] **Step 1: Write the failing test**

Create `tests/integration/browser_extension_integration_test.go`:

```go
package integration_test

import (
    "context"
    "net/http/httptest"
    "strings"
    "testing"
    "time"

    "github.com/gorilla/websocket"
    "github.com/stretchr/testify/require"

    "odin-os/internal/adapters/huginnbrowser"
    "odin-os/internal/api/http"
    "odin-os/internal/executors/browser"
    "odin-os/internal/store/sqlite"
)

func TestBrowserExtensionLocalTaskFlow(t *testing.T) {
    t.Parallel()
    store := openTestStore(t)
    pool := huginnbrowser.NewConnectionPool()

    // Mock extension connection
    srv, clientConn := newWSTestServer(t, pool)
    defer srv.Close()
    defer clientConn.Close()

    driver := huginnbrowser.NewExtensionDriver(pool, "test-conn")
    remoteAdapter := &huginnbrowser.StubAdapter{}

    svc := &browser.Service{
        Store:        store,
        Adapter:      remoteAdapter,
        LocalAdapter: driver,
    }

    // Simulate extension echo
    go func() {
        for {
            var req huginnbrowser.Request
            if err := clientConn.ReadJSON(&req); err != nil {
                return
            }
            resp := huginnbrowser.Response{Status: "success", VisitedURLs: req.StartURLs}
            if err := clientConn.WriteJSON(resp); err != nil {
                return
            }
        }
    }()

    ctx := context.Background()
    result, err := svc.Run(ctx, browser.ReadOnlyTask{
        Target:  "local",
        URLs:    []string{"https://example.com"},
        Objective: "test scrape",
    })
    require.NoError(t, err)
    require.Equal(t, "success", result.Status)
    require.NotZero(t, result.EvidenceID)
}

func TestBrowserExtensionOfflineFailsFast(t *testing.T) {
    t.Parallel()
    store := openTestStore(t)
    pool := huginnbrowser.NewConnectionPool() // empty
    driver := huginnbrowser.NewExtensionDriver(pool, "missing")

    svc := &browser.Service{
        Store:        store,
        Adapter:      &huginnbrowser.StubAdapter{},
        LocalAdapter: driver,
    }

    _, err := svc.Run(context.Background(), browser.ReadOnlyTask{
        Target: "local",
        URLs:   []string{"https://example.com"},
    })
    require.Error(t, err)
    require.Contains(t, err.Error(), "local_browser_offline")
}

func newWSTestServer(t *testing.T, pool *huginnbrowser.ConnectionPool) (*httptest.Server, *websocket.Conn) {
    handler := NewExtensionWSHandlerWithPool("test-key", pool)
    srv := httptest.NewServer(handler)

    wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/extension"
    headers := map[string][]string{"X-Extension-Key": {"test-key"}}
    conn, _, err := websocket.DefaultDialer.Dial(wsURL, headers)
    require.NoError(t, err)

    // Wait for registration
    time.Sleep(100 * time.Millisecond)
    return srv, conn
}
```

- [ ] **Step 2: Run the narrow test and confirm failure**

Run:

```bash
cd /home/orchestrator/repos/github/marcusgoll/odin-os && go test ./tests/integration -run TestBrowserExtension -count=1 -v
```

Expected:

```text
FAIL: TestBrowserExtensionLocalTaskFlow may fail if pool registration ID mismatch
```

- [ ] **Step 3: Implement the minimal change**

No code changes needed if Tasks 1-3 are complete. Adjust test if registration ID doesn't match.

- [ ] **Step 4: Run the narrow test and confirm pass**

Run:

```bash
cd /home/orchestrator/repos/github/marcusgoll/odin-os && go test ./tests/integration -run TestBrowserExtension -count=1 -v
```

Expected:

```text
PASS
```

- [ ] **Step 5: Run broader relevant checks**

Run:

```bash
cd /home/orchestrator/repos/github/marcusgoll/odin-os && go test ./tests/integration -count=1 -v
```

Expected:

```text
PASS (all existing integration tests still pass)
```

- [ ] **Step 6: Commit**

```bash
cd /home/orchestrator/repos/github/marcusgoll/odin-os && git add tests/integration/browser_extension_integration_test.go
cd /home/orchestrator/repos/github/marcusgoll/odin-os && git commit -m "test: e2e integration for extension local browser tasks"
```

---

## Final Verification

Run:

```bash
cd /home/orchestrator/repos/github/marcusgoll/odin-os && make build
cd /home/orchestrator/repos/github/marcusgoll/odin-os && go test ./... -count=1
cd /home/orchestrator/repos/github/marcusgoll/odin-os && make lint
```

Expected:

```text
All commands pass.
Build succeeds.
All tests pass.
No lint errors.
```

---

## Rollout Notes

- **Environment variable:** `ODIN_BROWSER_ADAPTER` can still be used; extension target overrides it when `--target=local` is passed.
- **Extension setup:** User must generate an API key (`odin apikey create --name=chrome-extension`) and enter it in the extension options page.
- **Tailscale:** Both laptop and homelab must be on the same Tailscale network.
- **Chrome Extension loading:** Load unpacked from `extensions/browser-control/` during development.
- **MCP setup:** Add to Kimi/Claude MCP config: `{"command": "odin", "args": ["mcp", "serve"]}`.

---

## Plan Changelog

| Date | Change |
|------|--------|
| 2026-05-20 | Initial plan. |
