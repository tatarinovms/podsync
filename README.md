# Podsync

<p align="center"><img src="docs/img/logo.png" alt="Podsync" width="400"></p>
<p align="center"><b>English</b> | <a href="README_RU.md">Русский</a></p>

[![Latest release](https://img.shields.io/github/v/release/tatarinovms/podsync?display_name=tag&sort=semver)](https://github.com/tatarinovms/podsync/releases/latest)
[![Docker image](https://img.shields.io/badge/ghcr.io-tatarinovms%2Fpodsync-2496ED?logo=docker&logoColor=white)](https://github.com/tatarinovms/podsync/pkgs/container/podsync)
[![Go version](https://img.shields.io/github/go-mod/go-version/tatarinovms/podsync)](go.mod)
[![License](https://img.shields.io/github/license/tatarinovms/podsync)](LICENSE)

Turn video channels, playlists, podcasts, and local audiobooks into RSS feeds for your podcast app. Podsync downloads episodes for offline listening. Use the built-in **Web Admin** to manage your library, play episodes, and retry failed downloads.

[Quick start](#quick-start) · [Sources](#supported-sources) · [Updates](#update-podsync) · [Browser extensions](#browser-extensions) · [MCP](#ai-clients-and-mcp) · [Documentation](#documentation)

## Quick start

### 1. Create `config.toml`

Save this as `config.toml` for a native install or `config/config.toml` for Docker. Replace `CHANGE_ME` before starting.

```toml
[server]
port = 8080

[server.admin]
enabled = true
username = "admin"
password = "CHANGE_ME"

[storage.local]
data_dir = "./data"

[database]
dir = "./db"
```

### 2. Start Podsync

**Docker Compose.** The image includes yt-dlp and ffmpeg. Save this as `compose.yaml` beside the `config/` directory. Mount the directory, not the file, so Web Admin can save changes to `config.toml`.

```yaml
services:
  podsync:
    image: ghcr.io/tatarinovms/podsync:latest
    restart: unless-stopped
    ports:
      - "8080:8080"
    environment:
      PODSYNC_CONFIG_PATH: /app/config/config.toml
    volumes:
      - ./config:/app/config
      - ./data:/app/data
      - ./db:/app/db
```

```bash
mkdir -p data db
docker compose up -d
```

**Native binary.** Install yt-dlp and ffmpeg. Extract the [release archive](https://github.com/tatarinovms/podsync/releases/latest) for Linux (`x86_64` or `arm64`), macOS Apple Silicon (`arm64`), or Windows (`x86_64`). From the directory containing the binary and `config.toml`, run:

```bash
./podsync --config config.toml
```

On Windows, run `./podsync.exe --config config.toml` in PowerShell. Go is needed only to [build from source](#development).

### 3. Add a feed and subscribe

1. Open [Web Admin](http://localhost:8080/admin) and sign in. If the source needs an API key, add it under **Sources & downloads**.
2. In **Podcasts**, choose **Add podcast** and paste the source URL. Use **Personal feeds** for individual links or uploads, and **Audiobooks** for local books.
3. Click **Subscribe** and copy the RSS URL into your podcast app. For playback on another device, set `server.hostname` to an address that device can reach. Use HTTPS if you expose Podsync over the internet.

## Supported sources

| Source | What you can add | Requirements |
|---|---|---|
| YouTube | Channels and playlists | YouTube Data API key for metadata |
| Rutube | Channels, playlists, profiles, and individual videos | No API key |
| VK Video | Channels, communities, users, and playlists on `vkvideo.ru`, `vk.com`, or `vk.ru` | VK token |
| Vimeo | Channels, groups, and users | Vimeo access token |
| SoundCloud | Playlists (`/user/sets/...`) | Uses a third-party client |
| RSS and Apple Podcasts | Podcast RSS feeds or Apple Podcasts show URLs | Apple Podcasts URLs resolve to the original RSS feed |
| Local files | Audiobook folders and Personal Feed uploads | Uploads up to 4 GiB |

Source restrictions and the installed yt-dlp version can affect downloads.

## What you can manage

- **Podcasts.** Schedule downloads, choose audio or video quality, filter episodes, and limit how many files you keep.
- **Personal Feeds.** Collect links and uploads. Rename, copy, or move episodes between feeds.
- **Audiobooks.** Serve local chapters in order with metadata and covers, without copying audio files.
- **Downloads.** Set cookies, HTTP or SOCKS proxies, and options per provider or feed. Check failed downloads in **Activity**.
- **Telegram.** Set up an optional private-chat bot in Web Admin without restarting. Add links, check status, retry downloads, and get failure or recovery alerts. See [setup and access controls](docs/telegram.md).
- **Matrix.** Add individual links to a Personal Feed from a private, unencrypted Matrix room. Set up link intake in **Access & integrations → Matrix**. See the [Matrix guide](docs/matrix.md).
- **Backups.** Export configuration, database state, covers, and optionally secrets. Backups exclude downloaded media. Restore keeps the destination storage paths and port by default.

Web Admin offers search, playback, and light and dark Catppuccin themes. See the [Web Admin and REST API guide](docs/web_admin.md) and [full configuration reference](config.toml.example) for settings and environment overrides.

## Update Podsync

**Native Linux or macOS.** On supported installations, open **System → Overview → Podsync Updates**. **Check updates** checks GitHub Releases. **Update Podsync** downloads the matching archive, verifies its SHA‑256 checksum, replaces the binary, and restarts Podsync. If the button is unavailable, see the [deployment guide](docs/deployment_guide_agents.md) for native upgrades.

**Docker.** Run this on the Docker host. If your Compose file still mounts `config.toml` directly, see the [migration note](docs/deployment_guide_agents.md#42-upgrading-docker--docker-compose) before switching to the new example.

```bash
docker compose pull
docker compose up -d
```

Browser extensions update separately from Podsync.

## Browser extensions

Podsync Share sends a YouTube, VK Video, or Rutube tab to a Personal Feed as audio or video. It shows the feed name and queued episode ID.

- **Firefox:** [Download the signed `.xpi`](https://github.com/tatarinovms/podsync/releases/download/v2.28.1/924c9395d5e947a39fac-1.0.7.xpi), open it in Firefox, and approve installation. See the [Firefox guide](extensions/podsync-firefox/README.md).
- **Chrome:** [Download the ZIP](extensions/podsync-chrome-1.0.7.zip?raw=true) and extract it. At `chrome://extensions`, turn on **Developer mode**, click **Load unpacked**, and select the folder containing `manifest.json`. See the [Chrome guide](extensions/podsync-chrome/README.md).

In **Connection settings**, enter your Podsync API URL (for example `https://podcast.example.com/api/v1`) and Web Admin credentials. Save, approve access to your Podsync server, and choose a Personal Feed.

## AI clients and MCP

Generate a configuration for **OpenCode v2**, **Hermes Agent**, or **Codex** in **Access & integrations → MCP**. Test it in the AI client: Web Admin's check verifies only the browser's connection.

Podsync supports HTTP JSON-RPC at `/mcp`, SSE at `/mcp/sse`, and local stdio (`podsync --config config.toml --mcp`). With stdio, the binary and configuration must be available on the client machine. MCP provides tools for feed management and access to logs, sync status, and download errors. The `diagnose_download_errors` prompt suggests fixes using up to 24 hours of available history; it does not apply changes.

See the [MCP guide](docs/mcp.md) for client examples and diagnostics. The [Podsync skill](.agents/skills/podsync/SKILL.md) provides agent instructions, not a connection. OpenCode and Codex discover it in the project; for Hermes, copy the folder to `~/.hermes/skills/podsync/`.

## Documentation

| Topic | Guides |
|---|---|
| Run and manage Podsync | [Deployment](docs/deployment_guide_agents.md) · [Web Admin and REST API](docs/web_admin.md) · [Health checks and monitoring](docs/monitoring_uptime_kuma.md) |
| Build a library | [Personal Feeds](docs/personal-feeds.md) · [Audiobooks](docs/audiobooks.md) |
| Control downloads | [Episode filters](docs/filters.md) · [Cron schedules](docs/cron.md) |
| Get API credentials | [YouTube](docs/how_to_get_youtube_api_key.md) · [VK Video](docs/how_to_get_vk_token.md) · [Vimeo](docs/how_to_get_vimeo_token.md) |
| Automate | [MCP](docs/mcp.md) · [Telegram bot](docs/telegram.md) · [Matrix link intake](docs/matrix.md) |

## Development

Install Go as specified in [go.mod](go.mod), plus yt-dlp and ffmpeg. In the source checkout, create the [minimal `config.toml`](#1-create-configtoml), then run:

```bash
make build
./bin/podsync --config config.toml
```

See the [developer guides](docs/dev/README.md) for architecture, tests, UI conventions, and releases. Repository rules are in [AGENTS.md](AGENTS.md).

## License

[MIT](LICENSE). Based on [mxpv/podsync](https://github.com/mxpv/podsync).
