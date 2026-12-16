# Podsync

<p align="center"><img src="docs/img/logo.png" alt="Podsync" width="400"></p>
<p align="center"><a href="README.md">English</a> | <b>Русский</b></p>

[![Последний релиз](https://img.shields.io/github/v/release/tatarinovms/podsync?display_name=tag&sort=semver)](https://github.com/tatarinovms/podsync/releases/latest)
[![Образ Docker](https://img.shields.io/badge/ghcr.io-tatarinovms%2Fpodsync-2496ED?logo=docker&logoColor=white)](https://github.com/tatarinovms/podsync/pkgs/container/podsync)
[![Версия Go](https://img.shields.io/github/go-mod/go-version/tatarinovms/podsync)](go.mod)
[![Лицензия](https://img.shields.io/github/license/tatarinovms/podsync)](LICENSE)

Podsync превращает видеоканалы, плейлисты, подкасты и локальные аудиокниги в RSS-ленты для подкаст-приложения. Он скачивает выпуски для прослушивания без интернета. Во встроенной веб-панели можно управлять библиотекой, слушать выпуски и повторять неудачные загрузки.

[Быстрый старт](#быстрый-старт) · [Источники](#поддерживаемые-источники) · [Обновление](#как-обновить-podsync) · [Расширения](#расширения-для-браузеров) · [MCP](#ai-клиенты-и-mcp) · [Документация](#документация)

## Быстрый старт

### 1. Создайте `config.toml`

Сохраните этот конфиг как `config.toml` для запуска готового бинарника или `config/config.toml` для Docker. Перед запуском замените пароль `CHANGE_ME`.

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

### 2. Запустите Podsync

**Docker Compose.** В образе уже есть yt-dlp и ffmpeg. Сохраните `compose.yaml` рядом с папкой `config/`. Подключите папку целиком, а не отдельный файл, чтобы веб-панель могла сохранять изменения в `config.toml`.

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

**Готовый бинарник.** Установите yt-dlp и ffmpeg. Распакуйте [архив релиза](https://github.com/tatarinovms/podsync/releases/latest) для Linux (`x86_64` или `arm64`), macOS на Apple Silicon (`arm64`) или Windows (`x86_64`). Из папки с бинарником и `config.toml` выполните:

```bash
./podsync --config config.toml
```

В Windows выполните `./podsync.exe --config config.toml` в PowerShell. Go нужен только для [сборки из исходников](#разработка).

### 3. Добавьте ленту и подпишитесь

1. Откройте [веб-панель](http://localhost:8080/admin) и войдите. Если источнику нужен ключ API, добавьте его в **Sources & downloads**.
2. В разделе **Podcasts** нажмите **Add podcast** и вставьте URL источника. Для отдельных ссылок и файлов используйте **Personal feeds**, для локальных книг — **Audiobooks**.
3. Нажмите **Subscribe** и скопируйте RSS-ссылку в подкаст-приложение. Если слушаете с другого устройства, укажите в `server.hostname` адрес, доступный этому устройству. Если открываете доступ к Podsync из интернета, используйте HTTPS.

## Поддерживаемые источники

| Источник | Что можно добавить | Требования |
|---|---|---|
| YouTube | Каналы и плейлисты | Ключ YouTube Data API для метаданных |
| Rutube | Каналы, плейлисты, профили и отдельные видео | Ключ API не нужен |
| VK Video | Каналы, сообщества, пользователи и плейлисты на `vkvideo.ru`, `vk.com` или `vk.ru` | Токен VK |
| Vimeo | Каналы, группы и пользователи | Токен доступа Vimeo |
| SoundCloud | Плейлисты (`/user/sets/...`) | Используется сторонний клиент |
| RSS и Apple Podcasts | RSS-ленты подкастов или ссылки на шоу Apple Podcasts | По ссылке Apple Podcasts Podsync находит исходную RSS-ленту |
| Локальные файлы | Папки аудиокниг и загрузки в персональные ленты | Загрузки до 4 ГиБ |

Загрузка зависит от ограничений источника и установленной версии yt-dlp.

## Что можно настроить

- **Подкасты.** Задавайте расписание загрузок, выбирайте качество аудио или видео, фильтруйте выпуски и ограничивайте число хранимых файлов.
- **Персональные ленты.** Собирайте ссылки и файлы. Переименовывайте, копируйте и переносите выпуски между лентами.
- **Аудиокниги.** Публикуйте локальные главы по порядку, с метаданными и обложкой. Podsync не копирует аудиофайлы.
- **Загрузки.** Настраивайте cookies, HTTP- и SOCKS-прокси, параметры провайдера или отдельной ленты. Ошибки загрузки видны в **Activity**.
- **Telegram.** Настройте бота для личного чата в веб-панели без перезапуска. Через бота можно добавлять ссылки, проверять состояние, повторять загрузки и получать уведомления об ошибках и восстановлении. См. [настройку и ограничения доступа](docs/ru/telegram.md).
- **Matrix.** Добавляйте ссылки в персональную ленту из закрытой комнаты Matrix без сквозного шифрования. Настройка — в **Access & integrations → Matrix**. См. [руководство](docs/ru/matrix.md).
- **Резервные копии.** Экспортируются конфиг, состояние БД, обложки и, по выбору, секреты. Скачанные медиафайлы не входят в копию. При восстановлении пути хранилища и порт целевого сервера сохраняются по умолчанию.

В веб-панели есть поиск, плеер, светлая и тёмная темы Catppuccin. Параметры и переменные окружения описаны в [руководстве по веб-панели и REST API](docs/ru/web_admin.md) и [справочнике конфигурации](config.toml.example).

## Как обновить Podsync

**Нативная установка Linux или macOS.** Если установка поддерживает обновление из веб-панели, откройте **System → Overview → Podsync Updates**. **Check updates** проверяет релизы на GitHub. **Update Podsync** скачивает подходящий архив, сверяет контрольную сумму SHA‑256, заменяет бинарник и перезапускает Podsync. Если кнопка недоступна, см. [обновление нативной установки](docs/ru/deployment_guide_agents.md).

**Docker.** Выполните команды на Docker-хосте. Если старый Compose подключает `config.toml` как отдельный файл, перед переходом на новый пример прочитайте [примечание о переносе конфига](docs/ru/deployment_guide_agents.md#42-обновление-docker--docker-compose).

```bash
docker compose pull
docker compose up -d
```

Расширения браузеров обновляются отдельно от Podsync.

## Расширения для браузеров

Podsync Share отправляет вкладку YouTube, VK Video или Rutube в персональную ленту как аудио или видео. В окне расширения видно название ленты и ID выпуска в очереди.

- **Firefox:** [скачайте подписанный `.xpi`](https://github.com/tatarinovms/podsync/releases/download/v2.28.1/924c9395d5e947a39fac-1.0.7.xpi), откройте его в Firefox и подтвердите установку. См. [руководство](extensions/podsync-firefox/README.md).
- **Chrome:** [скачайте ZIP](extensions/podsync-chrome-1.0.7.zip?raw=true) и распакуйте его. На странице `chrome://extensions` включите **Режим разработчика**, нажмите **Загрузить распакованное расширение** и выберите папку с `manifest.json`. См. [руководство](extensions/podsync-chrome/README.md).

В **Connection settings** введите URL API Podsync (например, `https://podcast.example.com/api/v1`) и данные администратора. Сохраните настройки, разрешите доступ к серверу и выберите персональную ленту.

## AI-клиенты и MCP

В **Access & integrations → MCP** можно получить конфигурацию для **OpenCode v2**, **Hermes Agent** или **Codex**. Проверьте подключение в самом AI-клиенте: проверка в веб-панели подтверждает только доступ из браузера.

Podsync поддерживает HTTP JSON-RPC на `/mcp`, SSE на `/mcp/sse` и локальный stdio (`podsync --config config.toml --mcp`). Для stdio бинарник и конфиг должны быть доступны на компьютере клиента. Через MCP можно управлять лентами и читать журналы, статус синхронизации и ошибки загрузки. Промпт `diagnose_download_errors` предлагает исправления по доступной истории за последние 24 часа, но сам ничего не меняет.

Примеры подключения и диагностика — в [руководстве по MCP](docs/ru/mcp.md). [Скилл Podsync](.agents/skills/podsync/SKILL.md) содержит инструкции для агента, но не настраивает подключение. OpenCode и Codex находят его в проекте. Для Hermes скопируйте папку скилла в `~/.hermes/skills/podsync/`.

## Документация

| Тема | Руководства |
|---|---|
| Запуск и управление | [Развёртывание](docs/ru/deployment_guide_agents.md) · [Веб-панель и REST API](docs/ru/web_admin.md) · [Проверки состояния и мониторинг](docs/ru/monitoring_uptime_kuma.md) |
| Библиотека | [Персональные ленты](docs/ru/personal-feeds.md) · [Аудиокниги](docs/ru/audiobooks.md) |
| Правила загрузки | [Фильтры выпусков](docs/ru/filters.md) · [Расписание cron](docs/ru/cron.md) |
| Ключи API | [YouTube](docs/ru/how_to_get_youtube_api_key.md) · [VK Video](docs/ru/how_to_get_vk_token.md) · [Vimeo](docs/ru/how_to_get_vimeo_token.md) |
| Автоматизация | [MCP](docs/ru/mcp.md) · [Telegram-бот](docs/ru/telegram.md) · [Добавление ссылок из Matrix](docs/ru/matrix.md) |

## Разработка

Установите Go версии из [go.mod](go.mod), yt-dlp и ffmpeg. В папке исходников создайте [минимальный `config.toml`](#1-создайте-configtoml), затем выполните:

```bash
make build
./bin/podsync --config config.toml
```

Архитектура, тесты, правила интерфейса и выпуск версий описаны в [руководствах разработчика](docs/ru/development.md). Правила репозитория — в [AGENTS.md](AGENTS.md).

## Лицензия

[MIT](LICENSE). Основано на [mxpv/podsync](https://github.com/mxpv/podsync).
