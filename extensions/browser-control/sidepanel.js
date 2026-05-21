const DEFAULT_API_BASE = 'http://127.0.0.1:9444';
const DEFAULT_WS_URL = 'ws://127.0.0.1:9444/ws/extension';
const POLL_INTERVAL = 3000;

let currentTab = null;
let config = { apiBase: DEFAULT_API_BASE, apiKey: '', wsUrl: DEFAULT_WS_URL };

async function init() {
    await loadConfig();
    populateSettings();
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
    document.getElementById('btn-save-settings').addEventListener('click', saveSettings);
}

async function loadConfig() {
    const stored = await chrome.storage.local.get(['apiBase', 'apiKey', 'wsUrl']);
    if (stored.apiBase) config.apiBase = stored.apiBase;
    if (stored.apiKey) config.apiKey = stored.apiKey;
    if (stored.wsUrl) config.wsUrl = stored.wsUrl;
}

function populateSettings() {
    document.getElementById('setting-api-base').value = config.apiBase;
    document.getElementById('setting-api-key').value = config.apiKey;
    document.getElementById('setting-ws-url').value = config.wsUrl;
}

async function saveSettings() {
    config.apiBase = document.getElementById('setting-api-base').value.trim() || DEFAULT_API_BASE;
    config.apiKey = document.getElementById('setting-api-key').value.trim();
    config.wsUrl = document.getElementById('setting-ws-url').value.trim() || DEFAULT_WS_URL;
    await chrome.storage.local.set({
        apiBase: config.apiBase,
        apiKey: config.apiKey,
        wsUrl: config.wsUrl
    });
    showTaskStatus('Saved', 'Settings updated. Extension will reconnect.');
    // Trigger background reconnect
    chrome.runtime.sendMessage({type: 'reconnect'});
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
    return 'generic';
}

function getActionsForPageType(type) {
    const defaults = [{label: '📸 Screenshot', action: 'screenshot'}, {label: '📄 Extract', action: 'extract'}];
    if (type === 'job') return [{label: '📝 Fill Form', action: 'fill_form'}, ...defaults];
    return defaults;
}

const ACTION_TO_INTENT = {
    screenshot: 'browser_screenshot',
    extract: 'browser_extract',
    fill_form: 'browser_type'
};

async function onLocalAction(e) {
    const action = e.target.dataset.action;
    if (!action) return;
    const intent = ACTION_TO_INTENT[action] || action;
    await createTask(currentTab.url, 'local', intent);
}

async function createTask(url, target, intent) {
    if (!config.apiKey) {
        showTaskStatus('Error', 'API key not configured. Set it in Settings.');
        return;
    }
    try {
        const resp = await fetch(`${config.apiBase}/api/v1/tasks`, {
            method: 'POST',
            headers: {
                'Content-Type': 'application/json',
                'Authorization': `Bearer ${config.apiKey}`
            },
            body: JSON.stringify({type: 'browser', target, intent, url})
        });
        if (!resp.ok) {
            const text = await resp.text();
            throw new Error(text);
        }
        const data = await resp.json();
        showTaskStatus('Done', `${intent} on ${target}: ${data.status || 'ok'}`);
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
    if (!config.apiKey) return;
    try {
        const resp = await fetch(`${config.apiBase}/api/v1/browser/status`, {
            headers: {'Authorization': `Bearer ${config.apiKey}`}
        });
        if (!resp.ok) return;
        const data = await resp.json();
        document.getElementById('queue-count').textContent = data.queueCount || 0;
        document.getElementById('queue-status').textContent = data.queueCount ? `${data.queueCount} pending` : 'No pending tasks';
        updateConnectionStatus(data.connected ? 'connected' : 'disconnected');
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
