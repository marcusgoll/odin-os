#!/usr/bin/env python3
"""
End-to-end test for the Chrome Browser Control Extension.

This test:
1. Starts odin-os server
2. Serves a test HTML page
3. Launches Chrome with the extension loaded
4. Waits for the extension to connect via WebSocket
5. Sends a browser task via HTTP API
6. Verifies the extension executed the task
"""

import json
import os
import shutil
import socket
import subprocess
import sys
import tempfile
import time
import urllib.request
from pathlib import Path

# Configuration
REPO_ROOT = Path(__file__).parent.parent.parent.absolute()
EXTENSION_DIR = REPO_ROOT / "extensions" / "browser-control"
ADMIN_TOKEN = "test-token-12345"
ODIN_PORT = 9444
TEST_PAGE_PORT = 18080
TEST_TIMEOUT = 60


def get_free_port():
    s = socket.socket()
    s.bind(("", 0))
    port = s.getsockname()[1]
    s.close()
    return port


def main():
    print("=" * 60)
    print("Browser Control Extension E2E Test")
    print("=" * 60)

    chrome_debug_port = get_free_port()

    # 1. Ensure odin-os binary exists
    odin_bin = REPO_ROOT / "bin" / "odin"
    if not odin_bin.exists():
        print("ERROR: odin binary not found. Run 'make build' first.")
        sys.exit(1)

    # 2. Start test HTTP server
    test_dir = Path(tempfile.mkdtemp(prefix="odin-ext-test-"))
    test_html = test_dir / "index.html"
    test_html.write_text("""<!DOCTYPE html>
<html>
<head><title>Extension Test Page</title></head>
<body>
<h1>Hello from Extension Test</h1>
<p>This page is used to test the Odin Browser Control extension.</p>
<a href="https://example.com">Example Link</a>
</body>
</html>""")

    http_server = subprocess.Popen(
        [sys.executable, "-m", "http.server", str(TEST_PAGE_PORT)],
        cwd=str(test_dir),
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
    )
    print(f"[1/6] Test HTTP server started on port {TEST_PAGE_PORT}")

    # 3. Start odin-os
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

    # Wait for odin-os to be ready
    if not wait_for_url(f"http://127.0.0.1:{ODIN_PORT}/healthz", timeout=30):
        print("ERROR: odin-os failed to start")
        print(odin_log.read_text())
        cleanup(http_server, odin_proc, test_dir)
        sys.exit(1)
    print("[2/6] odin-os is ready")

    # 4. Prepare Chrome with extension
    chrome_profile = test_dir / "chrome-profile"
    chrome_profile.mkdir()

    # Create test extension with hardcoded config
    test_ext_dir = test_dir / "test-extension"
    shutil.copytree(EXTENSION_DIR, test_ext_dir)

    # Patch background.js with test config
    bg_js = test_ext_dir / "background.js"
    bg_content = bg_js.read_text()
    bg_content = bg_content.replace(
        "const DEFAULT_WS_URL = 'wss://odin-os.tailnet:8080/ws/extension';",
        f"const DEFAULT_WS_URL = 'ws://127.0.0.1:{ODIN_PORT}/ws/extension';"
    )
    bg_content = bg_content.replace(
        "const DEFAULT_API_KEY = '';",
        f"const DEFAULT_API_KEY = '{ADMIN_TOKEN}';"
    )
    bg_js.write_text(bg_content)

    # Patch sidepanel.js with test config defaults
    sp_js = test_ext_dir / "sidepanel.js"
    sp_content = sp_js.read_text()
    sp_content = sp_content.replace(
        "const DEFAULT_API_BASE = 'http://127.0.0.1:9444';",
        f"const DEFAULT_API_BASE = 'http://127.0.0.1:{ODIN_PORT}';"
    )
    sp_content = sp_content.replace(
        "const DEFAULT_WS_URL = 'ws://127.0.0.1:9444/ws/extension';",
        f"const DEFAULT_WS_URL = 'ws://127.0.0.1:{ODIN_PORT}/ws/extension';"
    )
    sp_js.write_text(sp_content)

    # Find Chrome binary
    chrome_bin = shutil.which("google-chrome") or shutil.which("chromium-browser") or shutil.which("chromium")
    if not chrome_bin:
        print("ERROR: Chrome not found")
        cleanup(http_server, odin_proc, test_dir)
        sys.exit(1)

    test_page_url = f"http://127.0.0.1:{TEST_PAGE_PORT}/index.html"
    chrome_args = [
        chrome_bin,
        f"--user-data-dir={chrome_profile}",
        f"--load-extension={test_ext_dir}",
        f"--remote-debugging-port={chrome_debug_port}",
        "--headless=new",
        "--no-sandbox",
        "--disable-gpu",
        "--disable-dev-shm-usage",
        "--window-size=1280,720",
        test_page_url,
    ]

    chrome_log = test_dir / "chrome.log"
    chrome_proc = subprocess.Popen(
        chrome_args,
        stdout=open(chrome_log, "w"),
        stderr=subprocess.STDOUT,
    )
    print(f"[3/6] Chrome started (pid {chrome_proc.pid}, debug port {chrome_debug_port})")

    # Wait for Chrome DevTools to be ready
    if not wait_for_url(f"http://127.0.0.1:{chrome_debug_port}/json/version", timeout=30):
        print("ERROR: Chrome failed to start")
        print(chrome_log.read_text())
        cleanup(http_server, odin_proc, test_dir, chrome_proc)
        sys.exit(1)
    print("[3/6] Chrome DevTools ready")

    # Verify the test page is open
    try:
        resp = urllib.request.urlopen(f"http://127.0.0.1:{chrome_debug_port}/json/list", timeout=5)
        tabs = json.loads(resp.read())
        tab_urls = [t.get("url", "") for t in tabs]
        print(f"[4/6] Chrome tabs: {tab_urls}")
    except Exception as e:
        print(f"[4/6] Could not list tabs: {e}")

    # 5. Wait for extension to connect
    print("[5/6] Waiting for extension WebSocket connection...")
    connected = False
    for i in range(20):
        try:
            req = urllib.request.Request(
                f"http://127.0.0.1:{ODIN_PORT}/api/v1/browser/status",
                headers={"Authorization": f"Bearer {ADMIN_TOKEN}"}
            )
            resp = urllib.request.urlopen(req, timeout=5)
            data = json.loads(resp.read())
            if data.get("connected"):
                connected = True
                print(f"[5/6] Extension connected! (after {i+1} attempts)")
                break
        except Exception:
            pass
        time.sleep(1)

    if not connected:
        print("ERROR: Extension did not connect within timeout")
        print("--- odin-os log ---")
        print(odin_log.read_text())
        print("--- chrome log ---")
        print(chrome_log.read_text())
        cleanup(http_server, odin_proc, test_dir, chrome_proc)
        sys.exit(1)

    # 6. Send browser task via HTTP API
    print("[6/6] Sending browser task...")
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

    try:
        resp = urllib.request.urlopen(req, timeout=30)
        result = json.loads(resp.read())
        print(f"[6/6] Task result: status={result.get('status')}, adapter_kind={result.get('adapter_kind')}")

        if result.get("status") == "completed" and result.get("adapter_kind") == "extension":
            print("\n" + "=" * 60)
            print("SUCCESS: Browser Control Extension E2E test passed!")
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

    cleanup(http_server, odin_proc, test_dir, chrome_proc)
    sys.exit(0 if success else 1)


def wait_for_url(url, timeout=30):
    for _ in range(timeout * 2):
        try:
            urllib.request.urlopen(url, timeout=2)
            return True
        except Exception:
            time.sleep(0.5)
    return False


def cleanup(http_server=None, odin_proc=None, test_dir=None, chrome_proc=None):
    if chrome_proc:
        chrome_proc.terminate()
        try:
            chrome_proc.wait(timeout=5)
        except subprocess.TimeoutExpired:
            chrome_proc.kill()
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
