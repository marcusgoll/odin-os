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
