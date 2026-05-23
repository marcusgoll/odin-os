# Odin Browser Control Extension

Chrome extension (Manifest V3) that connects your local browser to odin-os for agentic browsing via WebSocket.

## Architecture

- **Background Service Worker** (`background.js`) — Maintains a persistent WebSocket connection to odin-os. Receives browser task requests from the server and routes them to the active tab's content script.
- **Content Script** (`content.js`) — Injected into all HTTP/HTTPS pages. Executes DOM actions (navigate, click, type, extract, get DOM) and returns structured evidence.
- **Side Panel** (`sidepanel.html` + `sidepanel.js`) — Operator UI showing current page context, connection status, and quick-action buttons for local/remote browser tasks.

## Manual Setup & Testing

### 1. Prerequisites

- Chrome 109+ (Manifest V3 with service worker support)
- A running odin-os instance with the Browser Control Extension endpoints enabled
- Your odin-os admin token (for authentication)

### 2. Load the Extension into Chrome

1. Open Chrome and navigate to `chrome://extensions/`
2. Toggle **Developer mode** ON (top-right corner)
3. Click **Load unpacked**
4. Select the `extensions/browser-control/` directory from this repo
5. The extension will appear in your extensions list with ID `Odin Browser Control`

### 3. Configure the Extension

1. Click the extension icon in Chrome's toolbar (or open the side panel via the extension menu)
2. In the **Settings** section of the side panel, enter:
   - **API Base URL**: Your odin-os HTTP endpoint (e.g., `http://127.0.0.1:9444` or `https://odin-os.tailnet:8080`)
   - **API Key**: Your odin-os admin token
   - **WebSocket URL**: Your odin-os WebSocket endpoint (e.g., `ws://127.0.0.1:9444/ws/extension` or `wss://odin-os.tailnet:8080/ws/extension`)
3. Click **Save Settings**
4. The extension will auto-reconnect with the new configuration

### 4. Verify WebSocket Connection

1. Check the connection status indicator in the side panel — it should show **Connected** (green dot)
2. Or query the odin-os API directly:
   ```bash
   curl -s http://127.0.0.1:9444/api/v1/browser/status \
     -H "Authorization: Bearer YOUR_TOKEN"
   ```
   Expected response: `{"connected": true, "queueCount": 0}`

### 5. Test Local Browser Task

1. Open any web page in Chrome (e.g., `https://example.com`)
2. Open the Odin side panel
3. Under **Local Browser**, click **📄 Extract**
4. The side panel should show "Done" with the task result
5. Verify via odin-os logs or API that the task executed through the extension:
   ```bash
   curl -s -X POST http://127.0.0.1:9444/api/v1/tasks \
     -H "Content-Type: application/json" \
     -H "Authorization: Bearer YOUR_TOKEN" \
     -d '{"type":"browser","target":"local","intent":"browser_navigate","url":"https://example.com"}'
   ```

### 6. Test MCP Server Integration

1. Run the MCP server:
   ```bash
   export ODIN_ADMIN_TOKEN=your-token
   odin mcp serve
   ```
2. Send a JSON-RPC request:
   ```bash
   echo '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"browser_navigate","arguments":{"url":"https://example.com","target":"local"}}}' | odin mcp serve
   ```
3. Verify the task routes through the extension and returns evidence

## Protocol

### WebSocket Connection

The extension connects to `odin-os` via WebSocket at `/ws/extension`. Authentication uses the admin token passed as a query parameter:

```
ws://odin-os.example.com:8080/ws/extension?key=YOUR_TOKEN
```

### Message Format

The server and extension communicate using the `huginnbrowser.Request` / `huginnbrowser.Response` JSON format:

**Server → Extension (Request):**
```json
{
  "objective": "Navigate and extract",
  "start_urls": ["https://example.com"],
  "allowed_domains": ["example.com"],
  "max_pages": 1,
  "max_duration_seconds": 30,
  "mode": "browser"
}
```

**Extension → Server (Response):**
```json
{
  "status": "completed",
  "adapter_kind": "extension",
  "visited_urls": ["https://example.com"],
  "page_results": [...],
  "extracted_text_summary": "...",
  "action_log": ["extension_navigated", "extension_dom_captured"]
}
```

## Development

### Files

| File | Purpose |
|------|---------|
| `manifest.json` | Extension manifest (V3) — permissions, background, content scripts, side panel |
| `background.js` | Service worker — WebSocket client, heartbeat, reconnect logic |
| `content.js` | Content script — DOM automation (navigate, click, type, extract, get DOM) |
| `sidepanel.html` | Side panel markup |
| `sidepanel.js` | Side panel logic — settings, context polling, task creation |
| `styles.css` | Side panel styling |

### Permissions Required

- `tabs` / `activeTab` — Read current tab URL and title
- `scripting` — Inject content script into pages
- `storage` — Persist extension settings (API key, URLs)
- `host_permissions: http://*/*, https://*/*` — Run content script on all pages

## Automated Testing

A simulated extension E2E test is available that verifies the server-side WebSocket endpoint and HTTP API without requiring Chrome:

```bash
python3 tests/integration/browser_extension_simulated_e2e_test.py
```

This test:
1. Starts odin-os
2. Connects a Python WebSocket client (simulating the extension)
3. Verifies ping-pong and connection status
4. Sends a browser task via HTTP API
5. Confirms the task routes through the simulated extension and returns evidence
