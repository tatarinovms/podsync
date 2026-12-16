# Matrix link intake

**English** | [Русский](./ru/matrix.md)

Send a link from Matrix to add an episode to an existing [Personal Feed](./personal-feeds.md). This integration is separate from the [Telegram bot](./telegram.md).

1. Create a dedicated Matrix account for Podsync. Use a private, invite-only room **without end-to-end encryption**, invite the account, and accept the invitation from that account. Give it permission to send messages.
2. Get the bot account's access token from your Matrix client or homeserver administrator. Treat it like a password; don't send it in chat.
3. In Podsync, open **Access & integrations → Matrix**. Enter the HTTPS homeserver URL for the **bot account**, the access token, the room **ID** (starts with `!`, not an alias), and **your own** Matrix ID (`@you:example.org`). Choose a Personal Feed and audio or video.
4. Turn on **Enable Matrix link intake** and select **Save**. Podsync checks the token and room membership before saving and starts intake without a restart.
5. Send one HTTP(S) media link on its own in a text message. Podsync replies with the feed and episode ID when queued. This confirms queueing, not a finished download. If the first message doesn't appear in the feed, send it again after initial sync.

A token entered in Web Admin is saved to `config.toml` with file mode `0600` and is never displayed again. To remove it, disable intake, save, then select **Remove token**. To change homeservers, supply a new token or remove the old one first.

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
```

`personal` is the built-in **My Feed**. For another Personal Feed, use the part before `.xml` in its RSS URL. The environment token overrides any saved token. When it is set, both the token and the homeserver are read-only in Web Admin. Change them in the process environment and `config.toml` respectively, then restart.

### Limits and backups

Podsync ignores other users, rooms, edits, attachments, and encrypted messages. It doesn't join rooms automatically, manage feeds, or send download alerts.

The first sync skips existing messages. Ordinary restarts resume from the position saved in `matrix-state.json` in the database directory. This file is not in portable backups. Changing the room, owner, token, homeserver, or target feed starts a fresh sync. If the homeserver truncates the timeline after a long interruption, some messages may not be processed.

Backups without secrets omit the saved Matrix token and disable Matrix intake in the exported config. Restoring without secrets, or restoring while using a Matrix token from the environment, keeps the target's Matrix settings. Environment tokens are never included in backups.
