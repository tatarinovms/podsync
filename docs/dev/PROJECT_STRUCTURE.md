# Project Structure & Package Responsibilities

See the [developer documentation index](./README.md) for related guides.

This document outlines the directory structure of **Podsync**, mapping each package and critical file to its responsibility in the overall architecture.

---

Go versions and libraries are defined in [`go.mod`](../../go.mod). Native runs
need `yt-dlp` and `ffmpeg`; see the [deployment guide](../deployment_guide_agents.md).
The downloader uses Deno for supported YouTube challenges when available; the
[Dockerfile](../../Dockerfile) bundles it with yt-dlp and ffmpeg.

## 1. Directory Tree Overview

```
.
├── cmd/podsync/              # CLI entry point, config, backup CLI, restart, queue, and Feed Manager
├── extensions/
│   ├── podsync-firefox/      # Firefox manifest and shared extension popup sources
│   ├── podsync-chrome/       # Chrome package builder and guide
│   └── podsync-chrome-*.zip  # Ready-to-unpack Chrome distribution
├── html/                     # Mirrored Web UI static assets (admin.css, admin.js, index.html, theme.js)
├── pkg/
│   ├── builder/              # Platform builders (YouTube, VK, Rutube, Audiobooks, etc.)
│   ├── backup/               # Portable system backup inspection, export, and restore
│   ├── db/                   # BadgerDB key-value metadata store
│   ├── feed/                 # RSS XML, OPML generation, API key rotation
│   ├── fs/                   # Filesystem abstraction (Local, S3, Virtual Mounter)
│   ├── jobqueue/             # Persistent disk-backed job queue with crash recovery
│   ├── logbuffer/            # In-memory circular log buffer
│   ├── mcp/                  # Model Context Protocol server (Stdio, SSE, Proxy)
│   ├── model/                # Core domain types (Feed, Episode, Provider constants)
│   ├── network/              # Shared HTTP client and custom DNS resolver
│   ├── personal/             # Personal curated feeds service (storage, reference counting, media links)
│   ├── selfupdate/           # Verified native binary updates from GitHub Releases
│   ├── matrix/               # Optional single-owner Personal Feed link intake
│   ├── telegram/             # Optional single-owner bot, polling controller, and delivery state
│   └── ytdl/                 # Wrapper around yt-dlp / youtube-dl CLI
├── services/
│   ├── migrate/              # Media filename migration tool
│   ├── update/               # Feed update orchestrator and episode matcher
│   └── web/                  # REST API server and Catppuccin Web Admin Console
│       └── ui/               # Embedded SPA assets (admin.css, admin.js, index.html, theme.js)
├── docs/                     # Guides, deployment documentation, and manuals
│   ├── dev/                  # Internal architecture, design, API, workflow, and review guides
│   └── ru/                   # Russian documentation
├── tests/e2e/               # Playwright browser regression suite and pinned npm dependencies
├── .agents/skills/podsync/   # Agent skill definition for MCP assistants
├── Dockerfile                # Multi-stage Docker container build
├── docker-compose.yml        # Docker compose service definition
└── config.toml.example       # Full configuration example
```

---

## 2. Package Breakdown

### 2.1 `cmd/podsync/` (Application Core)
- **`main.go`**: Parses command-line flags (`--config`, `--migrate-filenames`, `--mcp`, backup export/restore), sets up signal trapping (`SIGINT`, `SIGTERM`), initializes BadgerDB, cron scheduler, web server, and persistent update workers.
- **`config.go`**: Struct definition for `Config` loaded from TOML (`pelletier/go-toml`). Resolves environment variable overrides (`PODSYNC_CONFIG_PATH`, `PODSYNC_YOUTUBE_API_KEY`, `PODSYNC_VKVIDEO_API_KEY`, `PODSYNC_ADMIN_ENABLED`, etc.).
- **`backup_cli.go`**: Implements offline `--export-backup` and `--restore-backup` operations.
- **`config_atomic.go`**: Persists configuration through an atomic temporary-file replacement.
- **`feed_manager.go`**: Core `AppFeedManager` coordinator implementing `web.AdminManager`. Owns in-memory feed state, update admission, feed summaries, and the shared episode helpers (load, sort, media links). The same type is split by concern across `feed_manager_feeds.go` (create/update/delete), `feed_manager_tokens.go` (API keys and credentials), `feed_manager_config.go` (downloader, network, cookies, self-update), `feed_manager_status.go` (errors, recent downloads, logs), `feed_manager_backup.go` (backup/restore), `feed_manager_audiobooks.go` (import, chapter files, covers), `telegram_manager.go` (validated token, proxy, allowed-user, and enable changes with runtime polling control), and `ytdlp_version.go` (installed vs latest release diagnostics).
- **`update_queue.go`**: Bridges feed-manager updates to the persistent job queue, with buffered-channel fallback.
- **`restart_unix.go` / `restart_windows.go`**: Platform-specific process restart behavior used by native updates and restore workflows.
- **`disk_unix.go` / `disk_windows.go`**: Platform-specific disk storage inspection (free, used, and total bytes via `sys/unix.Statfs`).

### 2.2 `pkg/builder/` (Content Ingestion)
- **`builder.go`**: Defines the `Builder` interface (`Build(ctx, cfg) (*model.Feed, error)`) and factory constructor `New(...)`.
- **`audiobook.go`**: Scans local directory for audio files, parses ID3 tags (`APIC` cover, album, artist, track number), applies natural alphanumeric sorting, and builds a serial podcast feed.
- **`apple.go`**: Resolves Apple Podcasts show URLs to their source RSS feed through the iTunes Lookup API and page fallback.
- **`rss.go`**: Parses and mirrors generic podcast RSS feeds and supplies preview metadata.
- **`vkvideo.go`**: Interfaces with the official VK API v5.199. Resolves screen names, fetches community/user videos, handles pagination, and filters out live streams.
- **`rutube.go`**: Scrapes and indexes Rutube channels, playlists, user videos, and single videos via `yt-dlp`.
- **`youtube.go`**: Queries YouTube Data API v3 for channel and playlist metadata.
- **`vimeo.go`**, **`soundcloud.go`**: Handlers for Vimeo and SoundCloud APIs.
- **`url.go`**: URL parser determining provider (`youtube`, `vkvideo`, `rutube`, `audiobook`, `apple`, `rss`, `vimeo`, `soundcloud`).

### 2.3 `pkg/db/` (BadgerDB Data Layer)
- **`badger.go`**: Manages the lifecycle of the embedded BadgerDB instance.
- **`feed.go`**: Feed-level CRUD operations (`GetFeed`, `AddFeed`, `DeleteFeed`, `WalkFeeds`).
- **`episode.go`**: Episode-level operations (`GetEpisode`, `UpdateEpisode`, `DeleteEpisode`, `WalkEpisodes`).

### 2.4 `pkg/feed/` (RSS / iTunes Generation)
- **`xml.go`**: Generates RSS 2.0 XML with iTunes and Podcast 2.0 extensions. Enforces `itunes:block` for private feeds and `itunes:type=serial` for audiobooks.
- **`config.go`**: Feed configuration structs (`feed.Config`, `Filters`, `Custom`, `Cleanup`).
- **`keys.go`**: Thread-safe multi-key Round-Robin rotator for API keys.
- **`opml.go`**: Generates OPML subscriptions export file.

### 2.5 `pkg/personal/` (Personal Feeds Service)
- **`service.go`**: Core service orchestrating user-curated, universal podcast feeds. Coordinates transactional feed configurations, membership records, shared media reference counting, inline episode renaming, and dynamic XML enclosure generation.
- **`processor.go`**: Ingestion pipeline handling direct media URLs (MP3, OGG, OPUS, WAV, FLAC, MP4, MKV, WebM), platform URLs (YouTube, VK Video, Rutube), server local file paths (`file_path`), and multipart file uploads (up to 4 GiB) with automatic `ffmpeg` transcoding. Supports custom quality (`high`/`low`) and max video height (`480`, `720`, `1080`...) presets.
- **Copying, Moving & Renaming**: Supports copying episodes (allocating a new stable GUID referencing shared media), moving episodes (preserving the existing GUID), and renaming episodes with immediate RSS XML rebuild.
- **Library Integration**: Seamlessly integrated into the main Podcasts tab with a `Personal` filter, unified subscribe modal, and 6 dedicated MCP tools (`list_personal_feeds`, `get_personal_feed`, `create_personal_feed`, `add_personal_episode`, `delete_personal_episode`, `rename_personal_episode`).

### 2.6 `pkg/fs/` (Storage & Mounter)
- **`storage.go`**: `Storage` interface for saving and retrieving media and XML files.
- **`local.go`**: Local filesystem storage implementation.
- **`s3.go`**: AWS S3 storage backend.
- **`mounter.go`**: `fs.Mounter` interface enabling zero-copy virtual folder mounting for local audiobook feeds.

### 2.7 `pkg/jobqueue/` (Persistent Job Queue)
- **`queue.go`**: Disk-backed persistent job queue with crash recovery and worker concurrency controls for managing asynchronous feed updates.

### 2.8 `pkg/logbuffer/` (In-Memory Log Streamer)
- **`buffer.go`**: Thread-safe circular ring buffer capturing system log entries for live querying and real-time frontend streaming.

### 2.9 `pkg/mcp/` (Model Context Protocol)
- **`diagnostics.go`**: Builds the `diagnose_download_errors` prompt with a bounded 24-hour snapshot and separate context for unknown failure times.
- **`server.go`**: Implements the MCP protocol server exposing 34 tools, six resources (`podsync://feeds`, `podsync://system`, `podsync://tokens`, `podsync://logs`, `podsync://status`, `podsync://errors`), and three prompt handlers.
- **`proxy.go`**: `HTTPClientManager` that relays stdio JSON-RPC to a running instance's `POST /mcp` endpoint and provides a REST client for `web.AdminManager`.
- **`http.go`**: HTTP JSON-RPC and SSE transports for MCP clients.

### 2.10 `pkg/selfupdate/` (Native Release Updates)
- **`selfupdate.go`**: Fetches the latest GitHub Release, verifies the platform archive against `checksums.txt`, and atomically replaces a native Podsync executable.

### 2.11 `pkg/backup/`, `pkg/network/`, and `pkg/telegram/`
- **`pkg/backup/backup.go`**: Creates, validates, and restores portable archives containing config, a Badger backup stream, custom covers, and optional secrets, but no downloaded episode media.
- **`pkg/network/http_client.go`**: Builds the shared HTTP client and optional custom-DNS resolver used by provider APIs and RSS metadata requests.
- **`pkg/telegram/bot.go`**: Long-polling single-owner bot, command handling, notification queue, and persisted `telegram-state.json`.
- **`pkg/telegram/client.go`**: Builds the Bot API HTTP client with optional HTTP/HTTPS/SOCKS5 proxy routing.
- **`pkg/telegram/controller.go`**: Owns the polling lifecycle, validates tokens with `getMe`, applies enable/token/proxy/allowed-user changes without duplicate `getUpdates` loops, and supports rollback of pairing state. Called by the Web Admin Telegram manager in `cmd/podsync/telegram_manager.go`.

### 2.12 `services/web/` (HTTP Server & Web UI)
- **`server.go`**: HTTP server initialization, route registration, rate limiting middleware, Basic Auth & session auth, and static asset embedding.
- **`api.go`**: REST routing (`/api/v1/*`), shared request/response types, and authentication handlers. Domain handlers live in `api_feeds.go` (feeds, tokens, covers, preview), `api_system.go` (system metrics, backup, updates, logs, downloader, network), and `api_audiobooks.go` (audiobook library).
- **`personal.go`**: Personal Feed REST routing, uploads, queue submission, retry, copy, move, rename, and deletion.
- **`auth.go`**: Session cookie authentication, login rate-limiting checks, and admin credential verification.
- **`feed_patch.go`**: Atomic partial feed configuration update handler.
- **`rate_limiter.go`**: In-memory sliding-window IP rate limiter preventing brute-force login attempts.
- **`admin_types.go`**: Data transfer objects (`FeedSummary`, `FeedConfigUpdate`, `AudiobookDirInfo`, `SystemStats`).
- **`ui/`**: Modular Single Page Application and locally vendored Bootstrap, Bootstrap Icons/font, QR library, and shared custom select, embedded via `//go:embed ui/*` without CDN dependencies.

### 2.13 `services/update/` (Updater Pipeline)
- **`updater.go`**: Manages the feed synchronization lifecycle: queries builders, checks episode statuses, downloads new media, runs hooks, cleans old files, and generates RSS XML.
- **`matcher.go`**: Regex and filter matching logic for episodes (title, description, duration, age).

### 2.14 `extensions/` (Browser Integration)

**`extensions/podsync-chrome/`** assembles the shared popup into a Chrome Manifest V3 package in `dist/`. The source of the shared popup, transparent icons, and Firefox package is **`extensions/podsync-firefox/`**.

- **`manifest.json`**: Manifest V3 declaration, Firefox compatibility, `activeTab`/`storage` permissions, optional host permissions for the configured Podsync host, icon, and Mozilla data-collection disclosure.
- **`icons/`**: Shared transparent toolbar and extension icons based on `AppAssets_icon`.
- **`lib.js`**: Shared URL normalisation, provider detection, UTF-8 Basic Auth, API request, and audio/video payload helpers used by the popup.
- **`popup.html`, `popup.css`, `popup.js`**: Popup settings, submission flow, and queued-episode confirmation for supported YouTube, VK Video (`vkvideo.ru`, `vk.com`, `vk.ru`), and Rutube pages.
- **`tests/popup_test.js`**: Dependency-free Node.js suite for URL validation, non-ASCII credentials, API errors, format selection, manifest permissions, and popup behaviour with a mocked browser.
- **`README.md`**: Developer packaging, permission, test, and temporary-installation notes; signed `.xpi` builds are distributed as GitHub Release assets.
