# Podsync MCP Server (Model Context Protocol)

**English** | [Русский](./ru/mcp.md)


Podsync includes a built-in **MCP (Model Context Protocol)** server that enables autonomous AI assistants and agents (**OpenCode**, **Hermes Agent / Nous Hermes**, **Claude Desktop**, **Cursor**, **Cline**, **Antigravity**) to directly monitor, manage, and interact with podcast feeds, downloads, and errors.

---

## 1. Overview & Architecture

The MCP server operates in two interchangeable modes:

```
┌────────────────────────────────────────────────────────┐
│               AI Agent / Assistant                     │
│  (OpenCode / Hermes / Claude Desktop / Cursor / Cline) │
└───────────────────────┬────────────────────────────────┘
                        │
         ┌──────────────┴──────────────┐
         │                             │
   [1. Stdio Mode]              [2. Remote HTTP Mode]
   `podsync --mcp`             `http://<host>:8080/mcp/sse`
         │                             │
         ▼                             ▼
┌──────────────────┐          ┌──────────────────┐
│ Auto-Proxy /     │          │ Podsync Web      │
│ BadgerDB Storage │          │ HTTP Service     │
└──────────────────┘          └──────────────────┘
```

1. **Stdio Mode (`podsync --mcp`)**: Runs directly on the local machine over standard input/output.
   - **Auto-Proxy**: When launched, the CLI checks `http://localhost:<server.port>/health/ready`. If reachable, it forwards the complete JSON-RPC exchange to the daemon's `POST /mcp` endpoint using `[server.admin]` Basic Auth credentials. All 34 tools, including the six personal-feed tools, resources, prompts, and initialization responses come from that daemon. This prevents BadgerDB lock conflicts (`resource temporarily unavailable`) and keeps stdio and direct HTTP MCP behavior identical.
   - **Scope & Limitations**: The auto-proxy only probes plain HTTP on `localhost` at the configured `server.port`. It does not support TLS (HTTPS), custom external domain names, or reverse-proxy URL prefixes (e.g., `/podsync/`). If your service is behind a reverse proxy or deployed remotely, connect via **Remote HTTP Mode** instead.
   - **Standalone Mode**: If no daemon is listening on `localhost:<server.port>`, the CLI opens the database directly in standalone mode.
2. **Remote HTTP Mode (`/mcp/sse`)**: Built into the running web service, allowing remote agents running on other machines, in separate containers, or behind reverse proxies (Nginx/Traefik with HTTPS) to connect over HTTP/HTTPS with Basic Auth.

---

## 2. Tools Reference

The MCP server provides 34 specialized tools:

For a complete library inventory, call both `list_feeds` (channels and audiobooks)
and `list_personal_feeds` (curated personal feeds). An empty result from one does
not mean the entire library is empty.

### Monitoring & Status
| Tool Name | Arguments | Description |
|---|---|---|
| **`get_sync_status`** | `{}` | High-level status snapshot: active feeds, sync schedules, next cron runs, downloads past 24h, active error counts, and storage space. |
| **`get_download_errors`** | `feed_id` *(opt)*, `limit` *(opt, def: 20)* | List failed episode downloads with cleaned diagnostic causes (e.g., bot detection, 429 rate limits, private videos) and recommendations. |
| **`get_recent_downloads`** | `feed_id` *(opt)*, `limit` *(opt, def: 10)* | List recent successfully downloaded episodes with file sizes, publication dates, and direct media URLs. |
| **`get_system_stats`** | `{}` | Retrieve live system health, RAM usage, disk usage (`data_dir`), and availability of `yt-dlp` and `ffmpeg`. |
| **`get_podsync_update`** | `{}` | Check the latest GitHub Release and whether this native installation can install it. |
| **`update_podsync`** | `{}` | Install the latest verified GitHub Release and restart a native Podsync process. Docker deployments return an unavailable status. |
| **`get_system_logs`** | `level` *(opt)*, `search` *(opt)*, `feed_id` *(opt)*, `limit` *(opt, def: 50)* | Fetch recent system log entries from in-memory ring buffer, filterable by severity or query. |
| **`create_system_backup`** | `path` *(req)*, `include_secrets` *(opt, def: true)* | Write a portable `.tar.gz` backup to a server path. It includes config, a consistent Badger stream and covers, but never downloaded media. |
| **`get_backup_info`** | `path` *(req)* | Validate and inspect a backup manifest without changing the running instance. |

### Feed Management
| Tool Name | Arguments | Description |
|---|---|---|
| **`list_feeds`** | `{}` | List all configured podcast feeds, episode counts, total sizes, and feed URLs. |
| **`get_feed`** | `feed_id` *(req)* | Get detailed metadata for a feed along with the list of episodes and statuses (`downloaded`, `new`, `error`). |
| **`add_feed`** | `url` *(req)*, `format`, `quality`, `page_size`, `update_period`, `language` | Add a YouTube/VK Video/Rutube/Vimeo/SoundCloud source, generic podcast RSS feed, or Apple Podcasts show URL. Automatically updates `config.toml`. |
| **`delete_feed`** | `feed_id` *(req)*, `delete_files` *(opt, def: false)* | Remove a feed and optionally delete its downloaded media files from disk. |
| **`update_feed`** | `feed_id` *(req)* | Trigger an immediate update check and download cycle for a feed. |
| **`update_all_feeds`** | `{}` | Trigger an immediate update check and download cycle for all configured feeds. |
| **`update_feed_config`** | `feed_id` *(req)*, `cron_schedule`, `format`, `quality`, `page_size`, `keep_last`, `max_height`, `playlist_sort`, `private_feed`, `language` | Update supplied settings and save to `config.toml`; omitted fields are preserved. Invalid schedules are rejected. Audiobooks ignore cron schedules. |
| **`retry_episode`** | `feed_id` *(req)*, `episode_id` *(req)* | Reset an episode that failed to download so Podsync attempts downloading it again. |

### Downloader & Authentication
| Tool Name | Arguments | Description |
|---|---|---|
| **`get_downloader_config`** | `{}` | Get yt-dlp binary path, custom binary override, version, self-update status, timeout, cookies status, and proxy settings. |
| **`update_downloader_config`** | `timeout`, `proxy`, `cookies_from_browser`, `language`, `custom_binary`, `self_update` | Update yt-dlp downloader options, proxy, preferred audio language, custom binary override, or self-update behavior. |
| **`get_network_config`** | `{}` | Get custom DNS servers for provider API and RSS metadata requests. |
| **`update_network_config`** | `dns_servers` *(req, string array)* | Set DNS server IP addresses; pass `[]` to restore the system resolver. |
| **`test_downloader`** | `url` *(opt)* | Test yt-dlp downloader against a video URL to verify cookies and connectivity. |
| **`get_tokens`** | `{}` | View current API key status (masked for security) for YouTube, VK Video, Rutube, Vimeo, and SoundCloud. |
| **`update_tokens`** | `provider` *(req)*, `tokens` *(req)* | Update API tokens (supports multiple tokens for automatic round-robin rotation). |
| **`delete_tokens`** | `provider` *(req)*, `index` *(opt)* | Delete a specific API token by index, or clear all configured tokens for a provider from `config.toml`. |

### Personal Feeds Management
| Tool Name | Arguments | Description |
|---|---|---|
| **`list_personal_feeds`** | `{}` | List all curated personal podcast feeds, episode counts, total sizes, and feed URLs. |
| **`get_personal_feed`** | `feed_id` *(req)* | Get metadata and all episodes (with status, source URL/file, and media URL) for a personal feed. |
| **`create_personal_feed`** | `title` *(req)*, `description`, `cover_art`, `playlist_sort`, `private_feed` | Create a new curated personal podcast feed. |
| **`add_personal_episode`** | `feed_id` *(req)*, `url` *(opt)*, `file_path` *(opt)*, `title` *(opt)*, `format` *(opt: audio/video/auto)*, `quality` *(opt: high/low)*, `max_height` *(opt: 480/720/1080)* | Add an episode to a personal feed from a URL (YouTube, VK, Rutube, direct audio/video link) or a local file path. |
| **`delete_personal_episode`** | `feed_id` *(req)*, `episode_id` *(req)* | Delete an episode from a personal feed and clean up storage. |
| **`rename_personal_episode`** | `feed_id` *(req)*, `episode_id` *(req)*, `title` *(req)* | Rename an episode in a personal podcast feed. |

### Audiobooks Management
| Tool Name | Arguments | Description |
|---|---|---|
| **`list_audiobook_dirs`** | `{}` | List available directories in audiobooks storage, showing track count, total size, cover status, and linked feed status. |
| **`import_audiobook`** | `dir_name` *(req)*, `feed_id`, `title`, `author`, `description` | Import a local audiobook folder into a serial podcast feed (Podcast 2.0 / Apple Podcasts serial format). Audiobooks do not use cron schedules. |
| **`delete_audiobook_dir`** | `dir_name` *(req)* | Delete an audiobook folder and all its audio files from disk (and remove any linked podcast feed). |

### Resources & Prompts
- **`podsync://feeds`**: Live JSON snapshot of all podcast feeds.
- **`podsync://system`**: System diagnostics, hardware usage, and binary paths.
- **`podsync://tokens`**: Current API token configurations and sources (ENV vs config.toml).
- **`diagnose_podsync`**: Comprehensive system diagnosis (missing tokens, download errors, system tools health).
- **`summarize_library`**: Executive summary of podcast feeds, disk usage, and suggested optimizations.

- **`podsync://logs`**: Latest 200 retained in-memory system logs; not a complete history.
- **`podsync://status`**: Synchronization schedules, download/error counts, and storage space.
- **`podsync://errors`**: Latest 100 current download errors with timestamps and recommendations.
- **`diagnose_download_errors`** (optional `feed_id`): Analyze failures from the last 24 hours and suggest proxy/cookies fixes. Embeds up to 100 current errors and 200 warning/error logs before time filtering, separates errors with unknown times, and discloses incomplete history. Uses failure timestamps, not publication dates. Returns recommendations without changing settings or retrying downloads.

Read resources with `resources/read` and a `uri`; request the template with `prompts/get` and `{"name":"diagnose_download_errors","arguments":{"feed_id":"MY_FEED"}}`. Omit `arguments` to analyze all feeds. Available through stdio, HTTP, and SSE using the same server handlers.

---

## 3. How to Deploy & Connect MCP

### Method A: OpenCode v2

OpenCode v2 configures MCP servers in `opencode.json` (or `opencode.jsonc`) placed in your project root or globally in `~/.config/opencode/opencode.json`.

#### Option 1: Remote HTTP Mode (Recommended for running services)
```jsonc
{
  "$schema": "https://opencode.ai/config.json",
  "mcp": {
    "servers": {
      "podsync": {
        "type": "remote",
        "oauth": false,
        "url": "http://localhost:8080/mcp",
        "headers": {
          "Authorization": "Basic YWRtaW46c2VjcmV0cGFzc3dvcmQ=" // base64(username:password)
        },
        "disabled": false
      }
    }
  }
}
```

#### Option 2: Local Stdio Mode
```jsonc
{
  "$schema": "https://opencode.ai/config.json",
  "mcp": {
    "servers": {
      "podsync": {
        "type": "local",
        "command": [
          "/opt/podsync/bin/podsync",
          "--config",
          "/etc/podsync/config.toml",
          "--mcp"
        ],
        "disabled": false
      }
    }
  }
}
```

Verify in OpenCode:
```bash
opencode mcp list
```

---


### Stdio Proxy vs Standalone Mode
When starting with `podsync --config config.toml --mcp`:
1. **HTTP Proxy Mode**: Podsync checks if a primary daemon is already running locally on `http://localhost:<server.port>/health/ready`. If reachable, `--mcp` relays JSON-RPC directly to `POST /mcp` using Basic Auth credentials from `[server.admin]`. Personal-feed tools work through the same stdio connection; no separate REST implementation is needed. Note: this check targets `localhost` on the configured `server.port` (without reverse-proxy path or TLS wrappers).
2. **Standalone Daemon Mode**: If no local server is listening on `localhost:<server.port>`, the `--mcp` process initializes the database, storage, and feed manager directly to serve MCP tool requests.

The `initialize` response reports the serving binary's build version in
`serverInfo.version` (`dev` when no version is supplied). In proxy mode this is
the running daemon's version, even when the stdio client has a different version.

### Method B: Hermes Agent

Add to `~/.hermes/config.yaml`:

```yaml
mcp_servers:
  podsync:
    command: "/opt/podsync/bin/podsync"
    args: ["--config", "/etc/podsync/config.toml", "--mcp"]
```

### Method C: Codex

Add to `~/.codex/config.toml`:

```toml
[mcp_servers.podsync]
command = "/opt/podsync/bin/podsync"
args = ["--config", "/etc/podsync/config.toml", "--mcp"]
```

Paths must exist on the client machine. OpenCode v2 and Codex discover the project skill at `.agents/skills/podsync/SKILL.md`. For Hermes, copy the skill folder to `~/.hermes/skills/podsync/`. Installing the skill does not configure MCP.

## 4. Testing & Verification

### Test via Terminal (Direct JSON-RPC)
You can directly test the MCP server over HTTP using `curl`:

```bash
# Initialize and inspect serverInfo.version (use your configured port and credentials)
curl -u admin:secretpassword -X POST http://localhost:8080/mcp \
  -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"diagnostic","version":"1.0"}}}'

# Call get_sync_status
curl -u admin:secretpassword -X POST http://localhost:8080/mcp \
  -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_sync_status","arguments":{}}}'

# Call get_download_errors
curl -u admin:secretpassword -X POST http://localhost:8080/mcp \
  -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_download_errors","arguments":{"limit":5}}}'

# Call get_recent_downloads
curl -u admin:secretpassword -X POST http://localhost:8080/mcp \
  -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"get_recent_downloads","arguments":{"limit":5}}}'

# List personal feeds separately from channel feeds
curl -u admin:secretpassword -X POST http://localhost:8080/mcp \
  -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"list_personal_feeds","arguments":{}}}'
```

### Troubleshooting Older Stdio Clients

If stdio reports `personal feeds service is not enabled` but direct `POST /mcp`
returns personal feeds, update the binary used by the client's `command` and
restart that MCP connection. Older clients wrapped a REST proxy in a local MCP
server without attaching the personal-feed service. Updated clients relay the
entire MCP exchange to the daemon.

If `serverInfo.version` is still hardcoded to an older release, update and restart
the daemon as well, then reconnect and send `initialize` again. In proxy mode the
reported version belongs to the daemon. A 401 response means the Basic Auth
credentials in `[server.admin]` need checking; it does not mean the library is empty.

### Agent Skill Integration
To make AI agents fully autonomous when managing Podsync, provide them with the skill definition in:
- [`.agents/skills/podsync/SKILL.md`](../.agents/skills/podsync/SKILL.md)
