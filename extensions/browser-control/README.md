# Odin Browser Control Extension

## Setup

1. Generate an API key in odin-os:
   ```bash
   odin apikey create --name=browser-control-extension
   ```

2. Open Chrome and go to `chrome://extensions/`

3. Enable Developer mode

4. Click "Load unpacked" and select this directory

5. Open the extension options and enter your API key and odin-os URL

## Development

- `manifest.json` — Extension manifest (V3)
- `background.js` — Service worker (WebSocket client)
- `content.js` — Content script (DOM actions)
- `sidepanel.html` / `sidepanel.js` / `styles.css` — Side panel UI
