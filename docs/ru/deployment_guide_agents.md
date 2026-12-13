# Руководство по развертыванию и настройке для AI-агентов (OpenCode, Hermes)

[English](../deployment_guide_agents.md) | **Русский**

В этом руководстве собраны пошаговые автоматизированные инструкции для автономных агентов (**OpenCode**, **Hermes Agent / Nous Hermes**, **Antigravity**, **Claude Code**) по установке, настройке и эксплуатации Podsync.

---

## 1. Основной метод: Нативный сервис Linux Systemd (Рекомендуется)

Запуск Podsync напрямую в качестве сервиса `systemd` обеспечивает максимальную производительность, минимальный оверхед по памяти, прямой доступ к файловой системе и надёжный супервизинг процесса.

### Шаг 1.1: Установка системных зависимостей
Podsync требует наличия `ffmpeg` и `yt-dlp` (или `youtube-dl`).

**Debian / Ubuntu**:
```bash
sudo apt-get update && sudo apt-get install -y ffmpeg curl ca-certificates

# Установка актуального бинарника yt-dlp (рекомендуется вместо устаревшего пакета apt)
sudo curl -L https://github.com/yt-dlp/yt-dlp/releases/latest/download/yt-dlp -o /usr/local/bin/yt-dlp
sudo chmod a+rx /usr/local/bin/yt-dlp
```

**RHEL / CentOS / Rocky Linux / Fedora**:
```bash
sudo dnf install -y ffmpeg curl
sudo curl -L https://github.com/yt-dlp/yt-dlp/releases/latest/download/yt-dlp -o /usr/local/bin/yt-dlp
sudo chmod a+rx /usr/local/bin/yt-dlp
```

**Проверка зависимостей**:
```bash
yt-dlp --version
ffmpeg -version | head -n 1
```

---

### Шаг 1.2: Создание системного пользователя и директорий
Не запускайте Podsync из-под `root`. Создайте выделенного пользователя и папки:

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

### Шаг 1.3: Установка бинарника Podsync

#### Вариант A: Установка готового бинарника

Из [последнего стабильного релиза](https://github.com/tatarinovms/podsync/releases/latest)
скачайте Linux-архив для своей архитектуры (`x86_64` или `arm64`) и
`checksums.txt` в пустую папку. Проверьте архив перед распаковкой:

```bash
# Подставьте версию вместо <version>; для ARM64 замените x86_64 на arm64.
archive='Podsync_<version>_Linux_x86_64.tar.gz'
(
  set -e
  awk -v file="$archive" '$2 == file' checksums.txt | sha256sum --check --strict
  tar -xzf "$archive" podsync
)
```

Только если проверка прошла, установите распакованный бинарник:

```bash
sudo install -m 0755 ./podsync /opt/podsync/bin/podsync
/opt/podsync/bin/podsync --help
```

#### Вариант B: Сборка из исходников
Если сборка выполняется из клонированного репозитория:
```bash
make build
sudo cp bin/podsync /opt/podsync/bin/podsync
sudo chmod +x /opt/podsync/bin/podsync
```

---

### Шаг 1.4: Файл конфигурации (`/etc/podsync/config.toml`)
Создайте конфигурационный файл:

```toml
# /etc/podsync/config.toml

[server]
port = 8080
# Опционально: публичный URL за обратным прокси (например, "https://podcasts.example.com")
# hostname = "https://podcasts.example.com"

[server.admin]
enabled = true
username = "admin"
password = "ChangeMeSecretPassword!" # Обязательно замените пароль!

[storage]
  [storage.local]
  data_dir = "/var/lib/podsync/data"

[database]
dir = "/var/lib/podsync/db"

[downloader]
timeout = 15
# Опционально: файл cookies формата Netscape для обхода защиты YouTube
# cookies_file = "/var/lib/podsync/data/cookies.txt"

[tokens]
# vkvideo = "YOUR_VK_TOKEN"
# youtube = "YOUR_YOUTUBE_API_KEY"

[feeds]
  # Пример: Лента VK Video
  [feeds.MINAEV]
  url = "https://vkvideo.ru/@minaev_live"
  page_size = 10
  quality = "high"
  format = "audio"
  update_period = "6h"

  # Пример: Канал YouTube
  # [feeds.YOUTUBE_SAMPLE]
  # url = "https://www.youtube.com/channel/..."
  # page_size = 10
  # quality = "high"
  # format = "audio"
  # update_period = "6h"
```

Настройте безопасные права доступа:
```bash
sudo chown podsync:podsync /etc/podsync/config.toml
sudo chmod 600 /etc/podsync/config.toml
```

---

### Шаг 1.5: Настройка службы Systemd
Создайте unit-файл systemd:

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

# Ограничения безопасности
NoNewPrivileges=true
ProtectSystem=full
ProtectHome=true
PrivateTmp=true
ReadWritePaths=/var/lib/podsync /etc/podsync

# Вывод логов в journald
StandardOutput=journal
StandardError=journal

[Install]
WantedBy=multi-user.target
EOF
```

Примените конфигурацию и запустите сервис:
```bash
sudo systemctl daemon-reload
sudo systemctl enable --now podsync
```

**Проверка статуса и логов**:
```bash
sudo systemctl status podsync
sudo journalctl -u podsync -f -n 50
```

Проверка доступности healthcheck:
```bash
curl -fsS http://localhost:8080/health/ready
```

---

## 2. Альтернативный метод: Docker / Docker Compose

Используйте Docker, если целевая ОС отлична от Linux (например, macOS, Windows) или при нежелании вручную управлять системными пакетами (`ffmpeg`, `yt-dlp`).

### Шаг 2.1: Создание структуры папок
```bash
mkdir -p podsync-compose/{config,data,db}
cd podsync-compose
```

### Шаг 2.2: Создание `config/config.toml`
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

### Шаг 2.3: `docker-compose.yml`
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
```

> **Мониторинг здоровья контейнера:** Секция `healthcheck:` проверяет `/health/ready`. Благодаря этому в выводе `docker ps`, в Portainer, Container Manager на Synology NAS и Uptime Kuma рядом с контейнером `podsync` сразу отображается зелёный статус `(healthy)`, подтверждающий готовность сервиса и базы данных.

Подключайте каталог конфига, а не отдельный файл. При сохранении из Web Admin
Podsync записывает временный файл рядом с конфигом и заменяет его целиком.

### Шаг 2.4: Запуск контейнера
```bash
docker compose up -d

# Просмотр логов
docker compose logs -f

# Проверка health
curl -fsS http://localhost:8080/health/ready
```

---

## 3. Настройка интеграции MCP с OpenCode и Hermes

Для OpenCode v2, Hermes Agent и Codex используйте [руководство по MCP](mcp.md)
или сгенерируйте конфигурацию клиента в **Access & integrations → MCP**.
В руководстве описаны транспорты, примеры и диагностика подключения.

---

## 4. Обновление существующих установок

### 4.1: Обновление службы Linux Systemd

Для нативной установки, где пользователь службы имеет право записи в исполняемый файл Podsync, предпочтительна карточка **System → Podsync Updates**. Она проверяет контрольную сумму GitHub Release, заменяет бинарник и перезапускает процесс. Используйте ручную процедуру ниже, если для каталога бинарника нужны повышенные права.

Подготовьте и проверьте новый бинарник, как описано в
[варианте A](#вариант-a-установка-готового-бинарника), но пока не устанавливайте его.
Перед обновлением создайте [переносимый бэкап](#43-переносимый-бэкап-и-восстановление).
Когда проверенный файл будет готов, выполните из его папки:

```bash
sudo systemctl stop podsync
sudo cp /opt/podsync/bin/podsync /opt/podsync/bin/podsync.bak
sudo install -m 0755 ./podsync /opt/podsync/bin/podsync
sudo systemctl start podsync
curl -fsS --retry 5 --retry-connrefused http://localhost:8080/health/ready
```

Если проверка готовности не прошла, сначала посмотрите журнал:
`sudo journalctl -u podsync -n 50`. Возврат старого бинарника сам по себе
не отменяет изменения базы данных.

### 4.2: Обновление Docker / Docker Compose

Если старый Compose подключает `./config.toml` как отдельный файл, сначала
скопируйте актуальный конфиг в `config/config.toml` и замените подключение
каталога и переменную `PODSYNC_CONFIG_PATH` по примеру выше. Не меняйте тома
`data` и `db`.

Кнопка обновления в веб-панели намеренно не изменяет Docker-контейнеры. Для контейнерной установки выполните команды на Docker-хосте:

```bash
cd /path/to/podsync-compose

# 1. Загрузка свежего образа
docker compose pull

# 2. Пересоздание контейнера с сохранением volumes
docker compose up -d

# 3. Проверка статуса
docker compose ps
docker compose logs --tail=20 podsync
curl -fsS http://localhost:8080/health/ready
```

### 4.3: Переносимый бэкап и восстановление

Для интерактивной миграции используйте карточку **System → Backup & Restore**:
экспортируйте архив, проверьте его на целевом сервере, оставьте включённым
**Preserve current server storage paths & port** и запустите восстановление.
Архив содержит конфигурацию, согласованный поток Badger, пользовательские
обложки и опционально секреты, но никогда не содержит скачанные эпизоды.

На нативном сервере без Web Admin остановите службу, чтобы освободить Badger:

```bash
sudo systemctl stop podsync
sudo -u podsync /opt/podsync/bin/podsync --config /etc/podsync/config.toml --export-backup /var/lib/podsync/podsync-backup.tar.gz

# На целевом сервере пути хранилища и порт сохраняются по умолчанию.
sudo -u podsync /opt/podsync/bin/podsync --config /etc/podsync/config.toml --restore-backup /var/lib/podsync/podsync-backup.tar.gz
sudo systemctl start podsync
```

Используйте `--no-preserve-paths`, только если исходные пути и порт из архива
действительно подходят целевому серверу. MCP-инструменты
`create_system_backup` и `get_backup_info` создают и проверяют серверные архивы;
восстановление выполняется через Web Admin, REST или CLI.

---

## 5. Чек-лист операций для AI-агентов

| Действие | Рекомендуемый инструмент / команда |
|---|---|
| **Проверка готовности сервиса** | `curl -s http://localhost:8080/health/ready` или MCP-инструмент `get_sync_status` |
| **Анализ ошибок загрузки** | MCP-инструмент `get_download_errors` |
| **Просмотр свежих эпизодов** | MCP-инструмент `get_recent_downloads` |
| **Добавление нового канала** | MCP-инструмент `add_feed` (автоматически обновляет `config.toml`) |
| **Принудительное обновление** | MCP-инструмент `update_feed(feed_id)` |
| **Повтор ошибки эпизода** | MCP-инструмент `retry_episode(feed_id, episode_id)` |
| **Создание или проверка бэкапа** | Web Admin или MCP-инструменты `create_system_backup` / `get_backup_info` |
| **Обход защиты YouTube** | Загрузка Netscape `cookies.txt` через веб-панель или `PODSYNC_DOWNLOADER_COOKIES_FILE` |
