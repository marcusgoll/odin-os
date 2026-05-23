const DEFAULT_WS_URL = 'wss://odin-os.tailnet:8080/ws/extension';
const DEFAULT_API_KEY = '';
const HEARTBEAT_INTERVAL = 10000;
const RECONNECT_BASE = 1000;
const RECONNECT_MAX = 30000;

let ws = null;
let reconnectDelay = RECONNECT_BASE;
let heartbeatTimer = null;
let config = { wsUrl: DEFAULT_WS_URL, apiKey: DEFAULT_API_KEY };

async function loadConfig() {
    const stored = await chrome.storage.local.get(['wsUrl', 'apiKey']);
    if (stored.wsUrl) config.wsUrl = stored.wsUrl;
    if (stored.apiKey) config.apiKey = stored.apiKey;
}

function buildWsUrl() {
    const url = new URL(config.wsUrl);
    url.searchParams.set('key', config.apiKey);
    return url.toString();
}

async function connect() {
    if (ws) return;
    await loadConfig();
    if (!config.apiKey) {
        console.warn('[OdinExt] No API key configured, skipping connection');
        return;
    }
    try {
        ws = new WebSocket(buildWsUrl());
    } catch (err) {
        console.error('[OdinExt] WebSocket creation failed:', err);
        scheduleReconnect();
        return;
    }
    ws.onopen = () => {
        console.log('[OdinExt] Connected');
        reconnectDelay = RECONNECT_BASE;
        startHeartbeat();
    };
    ws.onmessage = async (event) => {
        try {
            const msg = JSON.parse(event.data);
            // Handle ping-pong from server echo loop
            if (msg.action === 'ping') {
                ws.send(JSON.stringify({action: 'pong'}));
                return;
            }
            const result = await handleRequest(msg);
            ws.send(JSON.stringify(result));
        } catch (err) {
            console.error('[OdinExt] Message handler error:', err);
            ws.send(JSON.stringify({
                status: 'failed',
                adapter_kind: 'extension',
                error_code: 'handler_error',
                error_message: err.message
            }));
        }
    };
    ws.onclose = () => {
        console.log('[OdinExt] Disconnected');
        stopHeartbeat();
        ws = null;
        scheduleReconnect();
    };
    ws.onerror = (err) => {
        console.error('[OdinExt] WebSocket error:', err);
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

async function handleRequest(req) {
    // req is a huginnbrowser.Request shape:
    // { objective, start_urls, allowed_domains, max_pages, max_duration_seconds, ... }
    const tab = await getActiveTab();
    if (!tab) {
        return buildResponse('failed', 'no_active_tab', 'No active tab available');
    }

    // Screenshots must be captured by the background script (chrome.tabs.captureVisibleTab)
    const objective = (req.objective || '').toLowerCase();
    if (objective.includes('screenshot') || req.screenshot === true) {
        return captureScreenshot(tab, req);
    }

    // Ensure content script is injected
    try {
        await chrome.scripting.executeScript({
            target: { tabId: tab.id },
            files: ['content.js']
        });
    } catch (e) {
        // Content script may already be injected
    }

    try {
        const result = await chrome.tabs.sendMessage(tab.id, req);
        return result;
    } catch (err) {
        return buildResponse('failed', 'content_script_error', err.message);
    }
}

async function captureScreenshot(tab, req) {
    try {
        const format = req.screenshot_format || 'png';
        const quality = format === 'jpeg' ? (req.screenshot_quality || 80) : undefined;
        const dataUrl = await chrome.tabs.captureVisibleTab(tab.windowId, {
            format: format,
            quality: quality
        });
        return {
            status: 'completed',
            adapter_kind: 'extension',
            visited_urls: [tab.url],
            page_results: [{
                url: tab.url,
                status: 'visited',
                mode: 'browser',
                title: tab.title || '',
                summary: 'Screenshot captured'
            }],
            extracted_text_summary: `Screenshot of ${tab.url}`,
            screenshots: [dataUrl],
            action_log: ['extension_screenshot_captured'],
            error_code: '',
            error_message: ''
        };
    } catch (err) {
        return buildResponse('failed', 'screenshot_failed', err.message);
    }
}

function buildResponse(status, errorCode, errorMessage) {
    return {
        status: status,
        adapter_kind: 'extension',
        visited_urls: [],
        page_results: [],
        extracted_text_summary: '',
        screenshots: [],
        action_log: [],
        error_code: errorCode || '',
        error_message: errorMessage || ''
    };
}

async function getActiveTab() {
    const tabs = await chrome.tabs.query({active: true, currentWindow: true});
    return tabs[0];
}

// Handle messages from content script and side panel
chrome.runtime.onMessage.addListener((request, sender, sendResponse) => {
    if (request.action === 'capture_screenshot') {
        (async () => {
            try {
                const tab = sender.tab || await getActiveTab();
                if (!tab) {
                    sendResponse({status: 'error', error: 'no_active_tab'});
                    return;
                }
                const dataUrl = await chrome.tabs.captureVisibleTab(tab.windowId, {format: 'png'});
                sendResponse({status: 'success', screenshot: dataUrl});
            } catch (err) {
                sendResponse({status: 'error', error: err.message});
            }
        })();
        return true; // async
    }
    if (request.type === 'reconnect') {
        (async () => {
            try {
                await loadConfig();
                if (ws) {
                    ws.close();
                }
                connect();
                sendResponse({status: 'reconnecting'});
            } catch (err) {
                sendResponse({status: 'error', error: err.message});
            }
        })();
        return true; // async
    }
});

chrome.runtime.onStartup.addListener(connect);
chrome.runtime.onInstalled.addListener(connect);
loadConfig().then(connect);
