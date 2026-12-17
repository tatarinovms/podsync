# Matrix link intake

**English** | [Русский](./ru/matrix.md)

Send a link from Matrix to add an episode to an existing [Personal Feed](./personal-feeds.md). This integration is separate from the [Telegram bot](./telegram.md).

1. Create a dedicated Matrix account for Podsync. Use a private, invite-only room **without end-to-end encryption**, invite the account, and accept the invitation from that account. Give it permission to send messages.
2. In Podsync, open **Access & integrations → Matrix**. Enter the HTTPS homeserver URL for the **bot account**, the room **ID** (starts with `!`, not an alias), and **your own** Matrix ID (`@you:example.org`). Choose a Personal Feed and format. For audio, choose **High** or **Low**. For video, choose a preferred maximum resolution or leave **No preference**.
3. Turn on **Enable Matrix link intake**. Open **Sign in with password**, enter the **bot account's** Matrix ID or username and password, and select **Sign in and save**. Podsync creates a separate Matrix device named **Podsync** and stores only its session token. If the server requires SSO or doesn't allow password sign-in, paste an access token from the bot account's client or administrator and select **Save** instead. Don't send passwords or tokens in chat.
4. When enabling, Podsync checks the session token and room membership before saving, then starts intake without a restart.
5. Send one HTTP(S) media link on its own in a text message. Podsync replies with the feed and episode ID when queued. This confirms queueing, not a finished download. If the first message doesn't appear in the feed, send it again after initial sync.

A token entered in Web Admin is saved to `config.toml` with file mode `0600` and is never displayed again. To remove it, disable intake, save, then select **Remove token**. To change homeservers, supply a new token or remove the old one first.

### Troubleshooting password sign-in

A homeserver can advertise `m.login.password` on `GET /_matrix/client/v3/login` and still reject a sign-in attempt. HTTP 403 with `M_FORBIDDEN` means the homeserver refused the bot credentials or account; it does not prove that the password is wrong or that password sign-in is disabled. Verify the bot's Matrix ID and account status, or ask the homeserver administrator to check the rejection.

Web Admin shows a fixed hint for recognized Matrix error codes (such as account deactivation or rate limiting). Otherwise, for a rejected HTTP response it shows only the status, not the response body or raw error code. Podsync does not retry the sign-in or save settings after a rejection.

### Setup without Web Admin

Set `PODSYNC_MATRIX_ACCESS_TOKEN` in the Podsync process environment (or pass it into the container). Add the following to `config.toml` and restart:

```toml
[matrix]
enabled = true
homeserver = "https://matrix.example.org"
room_id = "!room:example.org"
owner_id = "@you:example.org"
feed_id = "personal"
format = "audio"
audio_quality = "high" # audio only
max_height = 0 # video only; 0 means no preference
```

`personal` is the built-in **My Feed**. For another Personal Feed, use the part before `.xml` in its RSS URL. The environment token overrides any saved token. When it is set, password sign-in is unavailable and both the token and the homeserver are read-only in Web Admin. Change them in the process environment and `config.toml` respectively, then restart.

### Limits and backups

Quality settings apply to new links only. The defaults remain high-quality audio and no preferred maximum video resolution. The video downloader may use a higher resolution if it cannot find a compatible stream within the preference.

Podsync ignores other users, rooms, edits, attachments, and encrypted messages. It doesn't join rooms automatically, manage feeds, or send download alerts.

The first sync skips existing messages. Ordinary restarts resume from the position saved in `matrix-state.json` in the database directory. This file is not in portable backups. Changing the room, owner, token, homeserver, or target feed starts a fresh sync. If the homeserver truncates the timeline after a long interruption, some messages may not be processed.

Backups without secrets omit the saved Matrix token and disable Matrix intake in the exported config. Restoring without secrets, or restoring while using a Matrix token from the environment, keeps the target's Matrix settings. Environment tokens are never included in backups.
