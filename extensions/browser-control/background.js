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

chrome.runtime.onStartup.addListener(connect);
chrome.runtime.onInstalled.addListener(connect);
loadConfig().then(connect);
