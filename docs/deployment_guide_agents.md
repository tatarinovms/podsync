# Deployment & Setup Guide for AI Agents (OpenCode, Hermes)

**English** | [Русский](./ru/deployment_guide_agents.md)


This guide provides automated step-by-step instructions for autonomous agents (**OpenCode**, **Hermes Agent / Nous Hermes**, **Antigravity**, **Claude Code**) to deploy, configure, and operate Podsync.

---

## 1. Primary Method: Native Linux Systemd Service (Recommended)

Running Podsync natively as a `systemd` service provides maximum performance, minimal resource overhead, direct filesystem access, and seamless process supervision.

### Step 1.1: Install System Dependencies
Podsync requires `ffmpeg` and `yt-dlp` (or `youtube-dl`).

**Debian / Ubuntu**:
```bash
sudo apt-get update && sudo apt-get install -y ffmpeg curl ca-certificates

# Install latest yt-dlp binary (recommended over apt repository package)
sudo curl -L https://github.com/yt-dlp/yt-dlp/releases/latest/download/yt-dlp -o /usr/local/bin/yt-dlp
sudo chmod a+rx /usr/local/bin/yt-dlp
```

**RHEL / CentOS / Rocky Linux / Fedora**:
```bash
sudo dnf install -y ffmpeg curl
sudo curl -L https://github.com/yt-dlp/yt-dlp/releases/latest/download/yt-dlp -o /usr/local/bin/yt-dlp
sudo chmod a+rx /usr/local/bin/yt-dlp
```

**Verify dependencies**:
```bash
yt-dlp --version
ffmpeg -version | head -n 1
```

---

### Step 1.2: Prepare Dedicated User & Directory Layout
Never run Podsync as `root`. Create a dedicated system user and service directories:

```bash
sudo useradd -r -s /bin/false -d /var/lib/podsync podsync
sudo mkdir -p /opt/podsync/bin
sudo mkdir -p /etc/podsync
sudo mkdir -p /var/lib/podsync/data
sudo mkdir -p /var/lib/podsync/db

sudo chown -R podsync:podsync /var/lib/podsync
sudo chown -R podsync:podsync /etc/podsync
```

---

### Step 1.3: Install Podsync Binary

#### Option A: Install a release binary

From the [latest production release](https://github.com/tatarinovms/podsync/releases/latest),
download the Linux archive for your architecture (`x86_64` or `arm64`) and
`checksums.txt` into an empty directory. Verify the archive before extracting:

```bash
# Replace <version> and, for ARM64, x86_64 with arm64.
archive='Podsync_<version>_Linux_x86_64.tar.gz'
(
  set -e
  awk -v file="$archive" '$2 == file' checksums.txt | sha256sum --check --strict
  tar -xzf "$archive" podsync
)
```

Only after verification succeeds, install the extracted binary:

```bash
sudo install -m 0755 ./podsync /opt/podsync/bin/podsync
/opt/podsync/bin/podsync --help
```

#### Option B: Build from Source
If building directly from cloned repository source:
```bash
make build
sudo cp bin/podsync /opt/podsync/bin/podsync
sudo chmod +x /opt/podsync/bin/podsync
```

---

### Step 1.4: Configuration File (`/etc/podsync/config.toml`)
Create the configuration file:

```toml
# /etc/podsync/config.toml

[server]
port = 8080
# Optional: public reverse proxy URL (e.g. "https://podcasts.example.com")
# hostname = "https://podcasts.example.com"

[server.admin]
enabled = true
username = "admin"
password = "ChangeMeSecretPassword!" # Change this!

[storage]
  [storage.local]
  data_dir = "/var/lib/podsync/data"

[database]
dir = "/var/lib/podsync/db"

[downloader]
timeout = 15
# Optional: Netscape cookies file to bypass YouTube bot checks
# cookies_file = "/var/lib/podsync/data/cookies.txt"

[tokens]
# vkvideo = "YOUR_VK_TOKEN"
# youtube = "YOUR_YOUTUBE_API_KEY"

[feeds]
  # Example: VK Video Feed
  [feeds.MINAEV]
  url = "https://vkvideo.ru/@minaev_live"
  page_size = 10
  quality = "high"
  format = "audio"
  update_period = "6h"

  # Example: YouTube Channel Feed
  # [feeds.YOUTUBE_SAMPLE]
  # url = "https://www.youtube.com/channel/..."
  # page_size = 10
  # quality = "high"
  # format = "audio"
  # update_period = "6h"
```

Set secure permissions on the config file:
```bash
sudo chown podsync:podsync /etc/podsync/config.toml
sudo chmod 600 /etc/podsync/config.toml
```

---

### Step 1.5: Systemd Unit Setup
Create the systemd service file:

```bash
sudo tee /etc/systemd/system/podsync.service > /dev/null << 'EOF'
[Unit]
Description=Podsync Podcast Generator Service
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=podsync
Group=podsync
WorkingDirectory=/var/lib/podsync
ExecStart=/opt/podsync/bin/podsync --config /etc/podsync/config.toml
Restart=on-failure
RestartSec=5s

# Security sandboxing
NoNewPrivileges=true
ProtectSystem=full
ProtectHome=true
PrivateTmp=true
ReadWritePaths=/var/lib/podsync /etc/podsync

# Standard output to journald
StandardOutput=journal
StandardError=journal

[Install]
WantedBy=multi-user.target
EOF
```

Reload systemd and start service:
```bash
sudo systemctl daemon-reload
sudo systemctl enable --now podsync
```

**Inspect status and logs**:
```bash
sudo systemctl status podsync
sudo journalctl -u podsync -f -n 50
```

Verify service is responding:
```bash
curl -fsS http://localhost:8080/health/ready
```

---

## 2. Alternative Method: Docker / Docker Compose

Use Docker if the target OS is not Linux (e.g. macOS, Windows), or if managing system dependencies (`ffmpeg`, `yt-dlp`) on the host is inconvenient.

### Step 2.1: Directory Setup
Create a working directory for Podsync:
```bash
mkdir -p podsync-compose/{config,data,db}
cd podsync-compose
```

### Step 2.2: Prepare `config/config.toml`
Create `config/config.toml` in the working directory:
```toml
[server]
port = 8080

[server.admin]
enabled = true
username = "admin"
password = "ChangeMeSecretPassword!"

[storage]
  [storage.local]
  data_dir = "/app/data/"

[database]
dir = "/app/db/"

[tokens]
# vkvideo = "..."
# youtube = "..."

[feeds]
  [feeds.SAMPLE]
  url = "https://vkvideo.ru/@clanbeaver"
  page_size = 5
  quality = "high"
  format = "audio"
  update_period = "12h"
```

### Step 2.3: `docker-compose.yml`
Create `docker-compose.yml`:
```yaml
services:
  podsync:
    container_name: podsync
    image: ghcr.io/tatarinovms/podsync:latest
    restart: unless-stopped
    ports:
      - "8080:8080"
    environment:
      PODSYNC_CONFIG_PATH: /app/config/config.toml
    volumes:
      - ./data:/app/data/
      - ./db:/app/db/
      - ./config:/app/config
    healthcheck:
      test: ["CMD-SHELL", "wget --spider -q http://127.0.0.1:8080/health/ready || exit 1"]
      interval: 30s
      timeout: 5s
      retries: 3
      start_period: 10s
    # environment:
    #   - PODSYNC_VKVIDEO_API_KEY=YOUR_VK_TOKEN
    #   - PODSYNC_YOUTUBE_API_KEY=YOUR_YOUTUBE_API_KEY
```

> **Container Health Monitoring**: The `healthcheck:` block targets `/health/ready`. With this stanza, `docker ps`, Portainer, Synology Container Manager, and Uptime Kuma automatically display a green `(healthy)` indicator once the service and database are ready.

Mount the config directory, not the file. Web Admin writes a temporary file
next to the config and replaces the config atomically.

### Step 2.4: Launch Container
```bash
docker compose up -d

# Check logs
docker compose logs -f

# Check health
curl -fsS http://localhost:8080/health/ready
```

---

## 3. Configuring OpenCode & Hermes for MCP Integration

For OpenCode v2, Hermes Agent, and Codex, use the [MCP guide](mcp.md)
or generate a client configuration in **Access & integrations → MCP**.
The MCP guide is the source for transports, client examples, and troubleshooting.

---

## 4. Upgrade Guide for Existing Installations

When upgrading a running Podsync instance to a newer version:

### 4.1: Upgrading Linux Systemd Service

For a native installation whose service user can write the Podsync executable, the **System → Podsync Updates** card is the preferred method. It verifies the GitHub Release checksum, replaces the binary, and restarts the process. Use the manual procedure below when the binary directory requires elevated permissions.

First prepare and verify the replacement binary as in
[Option A](#option-a-install-a-release-binary), but do not install it yet.
Create a [portable backup](#44-portable-backup--restore) before upgrading.
When the verified binary is ready, run from its directory:

```bash
sudo systemctl stop podsync
sudo cp /opt/podsync/bin/podsync /opt/podsync/bin/podsync.bak
sudo install -m 0755 ./podsync /opt/podsync/bin/podsync
sudo systemctl start podsync
curl -fsS --retry 5 --retry-connrefused http://localhost:8080/health/ready
```

If readiness fails, inspect `sudo journalctl -u podsync -n 50` before deciding
whether to roll back. Restoring the binary alone does not undo database changes.

### 4.2: Upgrading Docker / Docker Compose

If your old Compose file mounts `./config.toml` directly, first copy the
current config to `config/config.toml` and update the config mount and
`PODSYNC_CONFIG_PATH` as shown above. Leave `data` and `db` mounts unchanged.

The web admin update button intentionally does not modify Docker containers. For containerized setups, run these commands on the Docker host:

```bash
cd /path/to/podsync-compose

# 1. Pull the newest image from GitHub Container Registry
docker compose pull

# 2. Recreate container with existing volumes (data and db are untouched)
docker compose up -d

# 3. Verify status
docker compose ps
docker compose logs --tail=20 podsync
curl -fsS http://localhost:8080/health/ready
```

### 4.3: Upgrading via Source Build (Git)

```bash
cd /path/to/cloned/podsync

# 1. Fetch latest commits or release tag
git fetch --tags
git checkout $(git describe --tags `git rev-list --tags --max-count=1`)

# 2. Rebuild binary
make build

# 3. Restart systemd service
sudo systemctl stop podsync
sudo cp bin/podsync /opt/podsync/bin/podsync
sudo systemctl start podsync
```

### 4.4: Portable Backup & Restore

The **System → Backup & Restore** card is preferred for interactive migrations:
export the archive, inspect it on the target, keep **Preserve current server
storage paths & port** enabled, and restore. The archive contains configuration,
a consistent Badger stream, custom covers, and optional secrets, but never
downloaded episode media.

For a headless native installation, stop the service so it does not hold the
Badger lock, then run:

```bash
sudo systemctl stop podsync
sudo -u podsync /opt/podsync/bin/podsync --config /etc/podsync/config.toml --export-backup /var/lib/podsync/podsync-backup.tar.gz

# On the target server; storage paths and port are preserved by default.
sudo -u podsync /opt/podsync/bin/podsync --config /etc/podsync/config.toml --restore-backup /var/lib/podsync/podsync-backup.tar.gz
sudo systemctl start podsync
```

Use `--no-preserve-paths` only when the archive's original storage locations
and port are intentionally valid on the target. MCP can create and inspect
server-side archives with `create_system_backup` and `get_backup_info`; restore
is deliberately performed through Web Admin, REST, or CLI.

## 5. Operational Checklist for AI Agents

When an agent needs to perform tasks on Podsync:

| Action | Recommended Tool / Command |
|---|---|
| **Check service readiness** | `curl -s http://localhost:8080/health/ready` or MCP tool `get_sync_status` |
| **Inspect download errors** | MCP tool `get_download_errors` |
| **View recent downloads** | MCP tool `get_recent_downloads` |
| **Add a new podcast channel** | MCP tool `add_feed` (auto-updates `config.toml`) |
| **Trigger immediate sync** | MCP tool `update_feed(feed_id)` |
| **Retry failed episode** | MCP tool `retry_episode(feed_id, episode_id)` |
| **Create or inspect backup** | Web Admin, or MCP tools `create_system_backup` / `get_backup_info` |
| **Bypass YouTube bot verification**| Upload Netscape `cookies.txt` via Admin UI or `PODSYNC_DOWNLOADER_COOKIES_FILE` |
