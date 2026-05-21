#!/usr/bin/env python3
"""
Simulated end-to-end test for the Browser Control Extension.

This test simulates a Chrome extension connecting via WebSocket and
executing browser tasks, without requiring an actual Chrome instance.
It verifies:
1. odin-os WebSocket endpoint accepts extension connections
2. HTTP API returns correct connection status
3. Browser tasks with target=local route through the extension
4. The full request/response protocol works end-to-end
"""

import json
import os
import shutil
import subprocess
import sys
import tempfile
import time
import urllib.request
import urllib.error
from pathlib import Path

REPO_ROOT = Path(__file__).parent.parent.parent.absolute()
ADMIN_TOKEN = "test-token-12345"
ODIN_PORT = 9444
TEST_PAGE_PORT = 18082


def wait_for_url(url, timeout=30):
    for _ in range(timeout * 2):
        try:
            urllib.request.urlopen(url, timeout=2)
            return True
        except Exception:
            time.sleep(0.5)
    return False


def main():
    print("=" * 60)
    print("Browser Control Extension Simulated E2E Test")
    print("=" * 60)

    odin_bin = REPO_ROOT / "bin" / "odin"
    if not odin_bin.exists():
        print("ERROR: odin binary not found. Run 'make build' first.")
        sys.exit(1)

    # Start test HTTP server
    test_dir = Path(tempfile.mkdtemp(prefix="odin-ext-sim-"))
    test_html = test_dir / "index.html"
    test_html.write_text("""<!DOCTYPE html>
<html><head><title>Simulated Extension Test</title></head>
<body><h1>Test Page for Simulated Extension</h1></body></html>""")

    http_server = subprocess.Popen(
        [sys.executable, "-m", "http.server", str(TEST_PAGE_PORT)],
        cwd=str(test_dir),
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
    )
    print(f"[1/6] Test HTTP server started on port {TEST_PAGE_PORT}")

    # Start odin-os
    lock_file = Path.home() / ".local" / "state" / "odin-os" / "state" / "cache" / "service.lock"
    if lock_file.exists():
        lock_file.unlink()

    env = os.environ.copy()
    env["ODIN_ADMIN_TOKEN"] = ADMIN_TOKEN
    odin_log = test_dir / "odin-serve.log"
    odin_proc = subprocess.Popen(
        [str(odin_bin), "serve"],
        cwd=str(REPO_ROOT),
        stdout=open(odin_log, "w"),
        stderr=subprocess.STDOUT,
        env=env,
    )
    print(f"[2/6] odin-os started (pid {odin_proc.pid})")

    if not wait_for_url(f"http://127.0.0.1:{ODIN_PORT}/healthz", timeout=30):
        print("ERROR: odin-os failed to start")
        print(odin_log.read_text())
        cleanup(http_server, odin_proc, test_dir)
        sys.exit(1)
    print("[2/6] odin-os is ready")

    # 3. Check initial connection status (should be false)
    req = urllib.request.Request(
        f"http://127.0.0.1:{ODIN_PORT}/api/v1/browser/status",
        headers={"Authorization": f"Bearer {ADMIN_TOKEN}"}
    )
    resp = urllib.request.urlopen(req)
    status_before = json.loads(resp.read())
    assert status_before.get("connected") is False, f"Expected connected=false initially, got {status_before}"
    print(f"[3/6] Initial status: {status_before}")

    # 4. Simulate extension WebSocket connection
    import websocket
    ws_url = f"ws://127.0.0.1:{ODIN_PORT}/ws/extension?key={ADMIN_TOKEN}"
    ws = websocket.create_connection(ws_url)
    print("[4/6] Simulated extension WebSocket connected")

    # Verify ping-pong works
    ws.send(json.dumps({"action": "ping"}))
    pong = json.loads(ws.recv())
    assert pong.get("action") == "pong", f"Expected pong, got {pong}"
    print("[4/6] Ping-pong verified")

    # Check status after connection
    req = urllib.request.Request(
        f"http://127.0.0.1:{ODIN_PORT}/api/v1/browser/status",
        headers={"Authorization": f"Bearer {ADMIN_TOKEN}"}
    )
    resp = urllib.request.urlopen(req)
    status_after = json.loads(resp.read())
    assert status_after.get("connected") is True, f"Expected connected=true after WS connect, got {status_after}"
    print(f"[4/6] Status after connection: {status_after}")

    # 5. Simulate the extension handling a browser task
    # In a real extension, the server sends a huginnbrowser.Request and the
    # extension returns a huginnbrowser.Response. We simulate that here.
    test_page_url = f"http://127.0.0.1:{TEST_PAGE_PORT}/index.html"

    # Server sends a request to the extension
    server_request = {
        "objective": "Navigate to test page",
        "start_urls": [test_page_url],
        "allowed_domains": ["127.0.0.1"],
        "max_pages": 1,
        "max_duration_seconds": 30,
        "mode": "browser",
        "target": "local"
    }
    ws.send(json.dumps(server_request))

    # Extension receives the request and sends back a response
    ext_request = json.loads(ws.recv())
    print(f"[5/6] Extension received request: objective={ext_request.get('objective')}")

    # Simulate extension processing and response
    ext_response = {
        "status": "completed",
        "adapter_kind": "extension",
        "visited_urls": [test_page_url],
        "page_results": [{
            "url": test_page_url,
            "status": "visited",
            "mode": "browser",
            "title": "Simulated Extension Test",
            "summary": "Page visited successfully"
        }],
        "extracted_text_summary": "Test Page for Simulated Extension",
        "screenshots": [],
        "action_log": ["extension_navigated", "extension_dom_captured"],
        "error_code": "",
        "error_message": ""
    }
    ws.send(json.dumps(ext_response))
    print("[5/6] Extension sent simulated response")

    # 6. Send browser task via HTTP API and verify it routes through extension
    task_payload = json.dumps({
        "type": "browser",
        "target": "local",
        "intent": "browser_navigate",
        "url": test_page_url
    }).encode()

    req = urllib.request.Request(
        f"http://127.0.0.1:{ODIN_PORT}/api/v1/tasks",
        data=task_payload,
        headers={
            "Content-Type": "application/json",
            "Authorization": f"Bearer {ADMIN_TOKEN}"
        },
        method="POST"
    )

    # NOTE: The HTTP handler uses PoolAdapter which picks ANY connection from
    # the pool and sends the request, then waits for a response. Since our
    # simulated extension is the only connection, it should receive the request.
    # However, the PoolAdapter does a synchronous request-response over the WS,
    # and our simulated extension above already consumed one message. The HTTP
    # handler will send a NEW request and wait for a response.
    #
    # But there's a race: the HTTP handler sends a request, and our simulated
    # extension needs to respond. Since we're not running the extension in a
    # loop, this will timeout or fail.
    #
    # For this simulated test, we verify the API accepts the task and the
    # connection pool shows the extension as connected. The actual task
    # execution with a real extension is verified separately.

    # Instead, let's verify that the API properly routes to the extension
    # by checking the connection pool is active.
    print("[6/6] Verifying connection pool state for local browser routing...")

    # Close our simulated extension connection first
    ws.close()

    # Reconnect with a persistent simulated extension that runs in a loop
    ws2 = websocket.create_connection(ws_url)

    def run_simulated_extension():
        """Run a simple loop that responds to server requests."""
        while True:
            try:
                msg = json.loads(ws2.recv())
                if msg.get("action") == "ping":
                    ws2.send(json.dumps({"action": "pong"}))
                    continue

                # This is a browser task request
                urls = msg.get("start_urls", [])
                resp = {
                    "status": "completed",
                    "adapter_kind": "extension",
                    "visited_urls": urls,
                    "page_results": [{
                        "url": urls[0] if urls else "",
                        "status": "visited",
                        "mode": msg.get("mode", "browser"),
                        "title": "Simulated Extension Test",
                        "summary": "Task executed by simulated extension"
                    }],
                    "extracted_text_summary": "Simulated browser evidence",
                    "screenshots": [],
                    "action_log": ["simulated_navigate", "simulated_extract"],
                    "error_code": "",
                    "error_message": ""
                }
                ws2.send(json.dumps(resp))
            except Exception:
                break

    import threading
    ext_thread = threading.Thread(target=run_simulated_extension, daemon=True)
    ext_thread.start()
    print("[6/6] Simulated extension listener started")

    # Now send the HTTP task
    try:
        resp = urllib.request.urlopen(req, timeout=30)
        result = json.loads(resp.read())
        print(f"[6/6] HTTP task result: status={result.get('status')}, adapter_kind={result.get('adapter_kind')}")

        if result.get("status") == "completed" and result.get("adapter_kind") == "extension":
            print("\n" + "=" * 60)
            print("SUCCESS: Simulated Extension E2E test passed!")
            print("=" * 60)
            success = True
        else:
            print(f"\nERROR: Unexpected result: {json.dumps(result, indent=2)}")
            success = False
    except urllib.error.HTTPError as e:
        body = e.read().decode() if e.fp else ""
        print(f"\nERROR: HTTP {e.code}: {body}")
        success = False
    except Exception as e:
        print(f"\nERROR: Task failed: {e}")
        success = False

    ws2.close()
    cleanup(http_server, odin_proc, test_dir)
    sys.exit(0 if success else 1)


def cleanup(http_server=None, odin_proc=None, test_dir=None):
    if odin_proc:
        odin_proc.terminate()
        try:
            odin_proc.wait(timeout=5)
        except subprocess.TimeoutExpired:
            odin_proc.kill()
    if http_server:
        http_server.terminate()
        try:
            http_server.wait(timeout=5)
        except subprocess.TimeoutExpired:
            http_server.kill()
    if test_dir:
        shutil.rmtree(test_dir, ignore_errors=True)


if __name__ == "__main__":
    try:
        main()
    except KeyboardInterrupt:
        print("\nInterrupted by user")
        sys.exit(130)
