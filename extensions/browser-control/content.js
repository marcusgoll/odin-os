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
