chrome.runtime.onMessage.addListener((request, sender, sendResponse) => {
    (async () => {
        try {
            let result;
            if (request.action) {
                result = await executeLegacyAction(request);
            } else {
                result = await handleBrowserRequest(request);
            }
            sendResponse(result);
        } catch (err) {
            sendResponse(buildResponse('failed', 'execution_error', err.message));
        }
    })();
    return true; // async
});

async function handleBrowserRequest(req) {
    // req follows huginnbrowser.Request shape
    const startUrls = req.start_urls || [];
    const objective = req.objective || '';
    const mode = req.mode || 'browser';
    const actionLog = [];

    // Navigate to first start_url if provided
    if (startUrls.length > 0) {
        const targetUrl = startUrls[0];
        if (window.location.href !== targetUrl) {
            window.location.href = targetUrl;
            // Navigation will unload this content script; return early
            return buildResponse('success', null, null, [targetUrl], actionLog);
        }
    }

    // Extract data based on objective hints
    const extractedTextSummary = extractSummary(objective);
    const title = document.title;
    const pageText = document.body ? document.body.innerText : '';

    // Build page result
    const pageResult = {
        url: window.location.href,
        status: 'visited',
        mode: mode,
        title: title,
        summary: extractedTextSummary
    };

    actionLog.push('extension_navigated');
    actionLog.push('extension_dom_captured');

    return {
        status: 'completed',
        adapter_kind: 'extension',
        visited_urls: [window.location.href],
        page_results: [pageResult],
        extracted_text_summary: pageText.substring(0, 2000),
        screenshots: [],
        selected_links: extractLinks(),
        action_log: actionLog,
        error_code: '',
        error_message: ''
    };
}

function buildResponse(status, errorCode, errorMessage, visitedUrls, actionLog) {
    return {
        status: status,
        adapter_kind: 'extension',
        visited_urls: visitedUrls || [],
        page_results: [],
        extracted_text_summary: '',
        screenshots: [],
        action_log: actionLog || [],
        error_code: errorCode || '',
        error_message: errorMessage || ''
    };
}

function extractSummary(objective) {
    const lower = objective.toLowerCase();
    if (lower.includes('screenshot')) return 'Screenshot requested (handled by background script)';
    if (lower.includes('extract') || lower.includes('scrape')) return 'Page content extracted';
    if (lower.includes('navigate')) return 'Navigated to target URL';
    return 'Browser task executed';
}

function extractLinks() {
    const links = [];
    document.querySelectorAll('a[href]').forEach(a => {
        if (links.length >= 20) return;
        links.push({
            text: a.innerText.trim().substring(0, 200),
            url: a.href,
            reason: 'page_link'
        });
    });
    return links;
}

async function executeLegacyAction(req) {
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
            return {status: 'success', data: extractLegacyData(req.query)};
        case 'getDom':
            return {status: 'success', dom: document.documentElement.outerHTML};
        case 'screenshot':
            // Delegate to background script for chrome.tabs.captureVisibleTab
            try {
                const dataUrl = await chrome.runtime.sendMessage({action: 'capture_screenshot'});
                return {status: 'success', screenshot: dataUrl};
            } catch (err) {
                return {status: 'error', error: err.message};
            }
        default:
            return {status: 'error', error: 'unknown_action'};
    }
}

function extractLegacyData(query) {
    if (query === 'text') return document.body.innerText;
    if (query === 'title') return document.title;
    if (query === 'links') return Array.from(document.querySelectorAll('a')).map(a => ({href: a.href, text: a.innerText}));
    return null;
}
