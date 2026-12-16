# Matrix link intake

**English** | [Русский](./ru/matrix.md)

Send a link from Matrix to add an episode to an existing [Personal Feed](./personal-feeds.md). This integration is separate from the [Telegram bot](./telegram.md).

1. Create a dedicated Matrix account for Podsync. Use a private, invite-only room **without end-to-end encryption**, invite the account, and accept the invitation from that account. Give it permission to send messages.
2. Get the dedicated account's access token from your Matrix client or homeserver administrator. Set `PODSYNC_MATRIX_ACCESS_TOKEN` in the Podsync process environment (or pass it into the container). Treat it like a password; don't put it in `config.toml` or send it in chat.
3. Add this to `config.toml`. Copy the room **ID** from the room settings, not the room alias. Use your own Matrix ID as the owner, not the bot account's ID.

   ```toml
   [matrix]
   enabled = true
   homeserver = "https://matrix.example.org"
   room_id = "!room:example.org"
   owner_id = "@you:example.org"
   feed_id = "personal"
   format = "audio"
   ```

   `homeserver` is the HTTPS Client-Server API base URL for the **bot account**. `personal` is the built-in **My Feed**; for another Personal Feed, use its ID (the part before `.xml` in its RSS URL). Set `format = "video"` for video; the default is audio.
4. Restart the Podsync daemon. After `Matrix: initial sync complete; accepting new links` appears in the log on first setup, send one HTTP or HTTPS media link on its own in a text message. Podsync replies with the feed and episode ID when queued. This confirms queueing, not a finished download.

Podsync only accepts new plain-text links from the configured owner in the configured room. It ignores other users, rooms, edits, attachments, and encrypted messages. It doesn't join rooms automatically, manage feeds, or send download alerts. You can disable the integration with `enabled = false` and a restart.

The first sync skips existing messages. Ordinary restarts resume from the position saved in `matrix-state.json` in the database directory. This file is not in portable backups. If it is missing, credentials or room settings change, or the homeserver truncates the timeline after a long interruption, some messages may not be processed. Resend a link if it didn't appear in the feed. A backup can restore the Matrix settings but not the environment token; supply it separately or disable `[matrix]` before starting the restored daemon.
