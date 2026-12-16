# AGENTS.md

Podsync is a Go service that turns supported channels, playlists, RSS feeds,
local audiobooks, and curated Personal Feeds into podcast RSS. Start with the
[developer guides](docs/dev/README.md) for architecture, REST contracts, UI
conventions, tests, and packaging. User instructions live in [README.md](README.md)
and [README_RU.md](README_RU.md); configuration defaults and examples live in
[config.toml.example](config.toml.example). Use the Go version in [go.mod](go.mod).

## Where to work

| Area | Source of truth |
|---|---|
| Startup, configuration, feed lifecycle, queue admission, Telegram and Matrix settings | `cmd/podsync/` |
| Source metadata, RSS and Apple Podcasts, local audiobook discovery | `pkg/builder/` |
| Persistent jobs, metadata, local/S3 storage, zero-copy audiobook mounts | `pkg/jobqueue/`, `pkg/db/`, `pkg/fs/` |
| Mirrored feed updates, episode filtering, downloader, RSS generation | `services/update/`, `pkg/ytdl/`, `pkg/feed/` |
| Personal Feed membership, ingestion, shared media references | `pkg/personal/` |
| Backups, self-update, Telegram, Matrix, MCP | `pkg/backup/`, `pkg/selfupdate/`, `pkg/telegram/`, `pkg/matrix/`, `pkg/mcp/` |
| REST, sessions, rate limits, Web Admin | `services/web/`; embedded UI in `services/web/ui/`, mirrored in `html/` |
| Browser extensions | Shared popup, transparent PNGs and Firefox manifest in `extensions/podsync-firefox/`; Chrome builder in `extensions/podsync-chrome/` |

See the [package map](docs/dev/PROJECT_STRUCTURE.md), [architecture](docs/dev/ARCHITECTURE.md),
[REST API reference](docs/dev/API_GUIDELINES.md), [Web Admin guide](docs/web_admin.md),
and [UI design rules](docs/dev/DESIGN.md) instead of duplicating their inventories here.

## Behavioral invariants

- Preserve existing YouTube, Rutube, VK Video, Vimeo, SoundCloud, Apple Podcasts,
  RSS, and audiobook builder behavior. Preserve Badger transactions and honor
  context cancellation during long iterations. A Badger major migration must
  explicitly preserve existing data; do not open a v1 database as v4.
- When feed metadata or `private_feed` changes, queue a rebuild (`m.updates <- f`)
  so the served RSS reflects the change. Keep `config.toml`, in-memory config,
  and stored feed metadata aligned. Emit `<itunes:block>yes</itunes:block>` when
  `feed.PrivateFeed || cfg.PrivateFeed`.
- RSS and Apple Podcasts share the Download Scope behavior: changes to
  `page_size` or `keep_last` cancel the running update and queue a replacement.
  Audiobook feeds are serial, audio-only, use natural chapter order and zero-copy
  mounts, and must not run normal retention cleanup or cron scheduling.
- Validate filesystem paths with `filepath.Clean` and check containment with
  `filepath.Rel`; also preserve existing symlink checks. Apply this to audiobook
  paths, deletes, uploads, and archive handling.
- `personal://<feed_id>` jobs use separate Personal Feed configuration. A missing
  regular feed config does not mean deletion. Every claimed job must finish,
  fail, or intentionally yield/cancel. Copy creates a new GUID, move preserves
  the GUID, and media is only deleted at zero references when explicitly requested.
- Portable backups exclude downloaded media. Validate archive paths, manifest
  checksums, size limits, and the Badger stream before restore. Preserve target
  storage paths and port by default; keep secrets, covers, cookies, and database
  restore options explicit at the API/manager boundary.
- Telegram uses a private, single-owner chat. Check `allowed_user_id` (Telegram
  `from.id`, `0` for legacy pairing) before pairing, commands, and callbacks.
  Mismatches remain silent except for an empty callback acknowledgement. Owner
  changes must reset pairing state, drafts, and notifications as appropriate
  without resetting the polling offset. Preserve controller rollback on config
  write failure, per-link drafts, and short persisted retry callback keys.
  `PODSYNC_TELEGRAM_BOT_TOKEN` takes precedence; do not expose the token in API
  responses. Telegram pairing and configuration are web-only, not MCP tools.
- Matrix intake only accepts plain-text links from the configured owner in the
  configured room and skips history during initial sync. Web Admin saves settings atomically before switching pollers and never returns tokens. Environment tokens have priority and must not be sent to a homeserver chosen through the UI. Matrix configuration is web-only, not an MCP tool.

## Web Admin and extensions

- Read [the UI design guide](docs/dev/DESIGN.md) before changing the interface.
  Keep interface text in English and preserve user-provided text. Transliterate
  Cyrillic slugs to valid ASCII without rewriting display names.
- Use Catppuccin Mocha/Latte tokens (`--ctp-*`) and vendored assets, not default
  Bootstrap blue/slate or external CDNs. Mirror changed assets byte-for-byte
  between `services/web/ui/` and `html/`. Edit `tokens/podsync.json`, not generated
  CSS. Regenerate the mirror with `python3 scripts/build_podsync_theme.py` and
  verify via `--check`. Close Bootstrap modals via `closeModal(modalId)`, not a
  nullable `getInstance(...).hide()`.
- Podsync Share accepts only YouTube (`youtube.com`, `youtu.be`), VK Video
  (`vkvideo.ru`, `vk.com`, `vk.ru`), and Rutube. Reject look-alike hosts and drop
  fragments. Keep install-time permissions to `activeTab` and `storage`; request
  optional host access for the configured scheme and hostname from the settings
  submit gesture, before awaiting other work. Keep the port in API requests, not
  host patterns. Never declare `<all_urls>` or permanent host access.
- Keep audio/video options and display the queued feed and episode ID without
  closing the popup automatically. Show Podsync API errors to the user. Both
  browsers share one popup and artwork. Edit the sources, not Chrome `dist/`.

## MCP and skills

Podsync exposes 34 MCP tools over stdio, HTTP JSON-RPC (`/mcp`), and SSE
(`/mcp/sse`). A ready local daemon serves stdio requests through authenticated
`POST /mcp`; initialize the server version from the binary and preserve the
proxied daemon version. `update_feed_config` applies only supplied fields.
The six resources and three prompts (including `diagnose_download_errors`)
are listed in the [MCP guide](docs/mcp.md#resources--prompts).

- `list_feeds`, `get_feed`, `add_feed`, `delete_feed`, `update_feed`, `update_all_feeds`, `update_feed_config`, `retry_episode`
- `list_personal_feeds`, `get_personal_feed`, `create_personal_feed`, `add_personal_episode`, `delete_personal_episode`, `rename_personal_episode`
- `list_audiobook_dirs`, `import_audiobook`, `delete_audiobook_dir`
- `get_download_errors`, `get_recent_downloads`, `get_sync_status`
- `get_system_stats`, `get_podsync_update`, `update_podsync`, `get_tokens`, `update_tokens`, `delete_tokens`
- `get_downloader_config`, `update_downloader_config`, `get_network_config`, `update_network_config`, `test_downloader`
- `get_system_logs`, `create_system_backup`, `get_backup_info`

When adding a capability to `web.AdminManager`, add its MCP tool or record a
web-only reason in `adminManagerMCPExposure`. On tool changes, sync
`getToolDefinitions()`, `callTool()`, the Web Admin `#tab-mcp` reference and its
HTML mirror, the [English](docs/mcp.md) and [Russian](docs/ru/mcp.md) MCP guides,
this list, and the Podsync skill. Run:

```bash
go test -v -run 'Test(MCPToolsDocumentationSync|AdminManagerMCPCoverage)' ./pkg/mcp/...
```

Quote scalar strings in `SKILL.md` frontmatter. When agent workflows change,
update `.agents/skills/podsync/` and synchronize `.gemini/skills/podsync/`,
`~/.gemini/config/skills/podsync/`, and `~/.gemini/antigravity-cli/skills/podsync/`.

## Verification and releases

- After Go changes, run `go test -race ./...`. For browser changes, run the
  [Playwright regression suite](tests/e2e/README.md) locally; CI currently builds
  the binary, not the browser suite. The dependency-free UI tests live in
  `services/web/`.
- For either extension, run `node extensions/podsync-firefox/tests/popup_test.js`.
  For Firefox also run `npx --yes web-ext@8 lint --source-dir extensions/podsync-firefox`.
  Bump the manifest version for every AMO submission and preserve the Gecko
  data-collection disclosure. Package with `manifest.json` at the archive root.
  Build Chrome with `node extensions/podsync-chrome/build.js` and regenerate its
  versioned ZIP. See the [extension packaging workflow](docs/dev/WORKFLOW.md#43-firefox-extension-packaging).
- Keep one current signed Firefox `.xpi` in `extensions/` for the release job
  to attach. Link the GitHub Release asset, not the unlisted AMO file. When the signed asset or Chrome ZIP changes, update links in
  both READMEs, both Personal Feeds guides, and the corresponding extension guide.
- The native updater consumes `releases/latest`. Keep GoReleaser v2 syntax and
  include `checksums.txt` and native archives for `Linux_x86_64`, `Linux_arm64`,
  `Darwin_arm64`, and `Windows_x86_64`. The release job checks draft assets before
  marking the native release Latest. Do not mark an extension-only release as
  Latest. Provide `TAG` and `COMMIT` to Docker builds; `.git` is not in the context.
- Before completing any change, review both READMEs, affected English and Russian
  guides, and agent skills. Update changed behavior in the same commit, verify
  links and examples, and run applicable synchronization checks. Before tagging
  or publishing, review all changes since the previous release, including upgrade
  instructions, versions, defaults, downloads, and any affected installed skills.
  Do not release with known stale documentation.
