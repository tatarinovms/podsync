# Podsync Share for Chrome

Send the current YouTube, VK Video (`vkvideo.ru`, `vk.com`, `vk.ru`), or Rutube tab to a Podsync Personal Feed. Select MP3 audio or MP4 video, audio quality, and (for video) a maximum resolution. After Podsync accepts the link, the popup shows the feed name and queued episode ID without closing itself.

## Install in desktop Chrome

This version is not listed in the Chrome Web Store. You can install it from the ZIP without Node.js.

1. [Download the Chrome ZIP](../podsync-chrome-1.0.7.zip?raw=true) and extract it into a folder you can keep.
2. Open `chrome://extensions`, enable **Developer mode**, then click **Load unpacked** and select the extracted folder containing `manifest.json`.
3. Open **Podsync Share** from the Chrome toolbar. In **Connection settings**, enter your Podsync API URL (for example `https://podcast.example.com/api/v1`) and Web Admin username and password. Click **Save and load feeds** and approve access to your server.
4. On a supported tab, choose a Personal Feed and click **Add current tab**. Set the format and quality, then click **Confirm add**.

To update, extract the new archive over the files in the same folder and click **Reload** on the extension card.

## Permissions and data

The only install-time permissions are `activeTab` and `storage`. The first allows Chrome to read the current tab's URL and title when you open the extension. The extension requests optional host access for the configured Podsync server's scheme and hostname when you save the connection. The actual request uses the configured URL, including any port. Remote servers require HTTPS; HTTP is allowed for `localhost` and `127.0.0.1`.

The URL and administrator credentials are stored in Chrome's extension-local storage. The popup uses them to connect to Podsync; it does not send analytics or tracking data.

## Development

Run `node extensions/podsync-chrome/build.js` from the repository root, then load `extensions/podsync-chrome/dist` in Chrome. See the [packaging workflow](../../docs/dev/WORKFLOW.md#44-chrome-extension-packaging) to update the ZIP.

The build copies the shared popup and helpers from [`../podsync-firefox/`](../podsync-firefox/), keeps the shared version and permission model, and generates a Chrome Manifest V3 package with the shared transparent PNG icons. Run both popup variants without npm dependencies:

```bash
node extensions/podsync-firefox/tests/popup_test.js
```
