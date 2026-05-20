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
