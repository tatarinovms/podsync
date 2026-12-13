# Podsync

<p align="center"><img src="docs/img/logo.png" alt="Podsync" width="400"></p>
<p align="center"><a href="README.md">English</a> | <b>Русский</b></p>

[![Latest Release](https://img.shields.io/github/v/release/tatarinovms/podsync?display_name=tag&sort=semver)](https://github.com/tatarinovms/podsync/releases/latest)
[![Docker Image](https://img.shields.io/badge/ghcr.io-tatarinovms%2Fpodsync-2496ED?logo=docker&logoColor=white)](https://github.com/tatarinovms/podsync/pkgs/container/podsync)
[![Go Version](https://img.shields.io/github/go-mod/go-version/tatarinovms/podsync)](go.mod)
[![License](https://img.shields.io/github/license/tatarinovms/podsync)](LICENSE)

Podsync превращает видеоканалы, плейлисты, готовые подкасты и локальные аудиокниги в RSS-ленты. Подпишитесь на них в подкаст-приложении для прослушивания офлайн, а загрузками управляйте через встроенную веб-панель.

Этот форк расширяет [mxpv/podsync](https://github.com/mxpv/podsync) персональными лентами, импортом аудиокниг, веб-панелью и интеграцией MCP.

[Возможности](#возможности) · [Быстрый старт](#быстрый-старт) · [Настройка](#настройка) · [Расширения](#расширения-для-браузеров) · [MCP](#ai-клиенты-и-mcp) · [Документация](#документация)

## Возможности

- **Подкаст-ленты:** загрузка аудио и видео, расписания обновлений, выбор качества, фильтры эпизодов и ограничения хранения.
- **Персональные ленты:** подборки из ссылок и файлов до 4 ГиБ; переименование, копирование и перенос эпизодов.
- **Аудиокниги:** локальные папки как серийные ленты с естественной сортировкой глав, метаданными и обложками. Аудиофайлы раздаются без дублирования.
- **Веб-панель:** поиск по библиотеке, плеер, повторные загрузки, обложки и журнал Activity. Светлая и тёмная темы Catppuccin.
- **Загрузчик:** cookies, HTTP/SOCKS-прокси с логином и паролем, общие маршруты и настройки провайдеров, переопределения для лент и диагностика URL.
- **Администрирование:** REST API, инструменты MCP, переносимые бэкапы, проверки состояния и нативные обновления с проверкой целостности на поддерживаемых установках Linux/macOS.
- **Telegram-бот:** добавление ссылок в персональные ленты, просмотр состояния, повтор загрузки и уведомления об ошибках и восстановлении в личном чате. Настраивается и включается в Web Admin без правки `config.toml` и перезапуска; доступ можно ограничить одним Telegram user ID, а трафик Bot API — направить через HTTP/SOCKS5-прокси. Поддерживает независимые черновики ссылок с кнопками Back/Cancel, повтор загрузки одной кнопкой и переход к эпизоду в Web Admin.

### Поддерживаемые источники

| Источник | Возможности и требования |
|---|---|
| YouTube | Каналы и плейлисты; для метаданных ленты нужен ключ YouTube Data API. Загрузка через yt-dlp. |
| Rutube | Каналы, плейлисты, профили и отдельные видео; ключ API не нужен. |
| VK Video | Каналы, сообщества, пользователи и плейлисты на `vkvideo.ru`, `vk.com` и `vk.ru`; нужен токен VK. |
| Vimeo | Каналы, группы и пользователи; нужен access token Vimeo. |
| SoundCloud | Плейлисты (`/user/sets/...`), через сторонний клиент. |
| RSS / Apple Podcasts | Зеркалирование подкаст-RSS или получение RSS по ссылке на шоу Apple Podcasts. |
| Локальные файлы | Папки аудиокниг и загрузки в персональные ленты. |

Скачивание зависит от ограничений источника и установленной версии yt-dlp.

## Быстрый старт

### 1. Создайте `config.toml`

В новой папке сохраните этот конфиг как `config.toml` для нативной установки
или как `config/config.toml` для Docker. Перед запуском замените пароль:

```toml
[server]
port = 8080
# Для доступа с других устройств задайте доступный им адрес:
# hostname = "https://podcast.example.com"

[server.admin]
enabled = true
username = "admin"
password = "CHANGE_ME"

[storage.local]
data_dir = "./data"

[database]
dir = "./db"
```

Полный [справочник конфигурации](config.toml.example) содержит примеры TLS, привязки к IP и провайдеров. Адаптируйте их перед использованием: это не минимальный конфиг для запуска.

### 2. Запустите Podsync

Выберите Docker или готовый бинарный файл.

**Docker Compose** уже включает yt-dlp и ffmpeg. Сохраните `compose.yaml` в родительской папке каталога `config/`:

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
docker compose pull
docker compose up -d
```

Подключайте каталог конфига, а не отдельный файл, чтобы Web Admin мог
заменять конфиг целиком при сохранении настроек.

**Готовый бинарный файл:** распакуйте [релиз](https://github.com/tatarinovms/podsync/releases/latest) для Linux (`x86_64` / `arm64`), macOS Apple Silicon (`arm64`) или Windows (`x86_64`). Установите yt-dlp и ffmpeg, затем запустите из папки с конфигом:

```bash
./podsync --config config.toml
```

В Windows используйте `./podsync.exe --config config.toml` в PowerShell. Go нужен только для [сборки из исходников](#разработка).

### 3. Добавьте ленту и подпишитесь

Откройте [http://localhost:8080/admin](http://localhost:8080/admin), войдите и добавьте источник. Если нужны ключи провайдера, настройте их в **Sources & downloads**. Для отдельных ссылок и файлов используйте **Personal feeds**, для локальных книг — **Audiobooks**.

Нажмите **Subscribe** и скопируйте RSS-ссылку в подкаст-приложение. Перед подпиской с другого устройства укажите доступный адрес сервера в `server.hostname`. При публикации сервиса в интернете используйте HTTPS.

## Настройка

Для повседневного управления используйте веб-панель. [config.toml.example](config.toml.example) описывает расширенные параметры и переменные окружения: расписания, очистку, нормализацию, шаблоны имён файлов, хранилище и DNS.

[Руководство по Web Admin / REST API](docs/ru/web_admin.md) описывает маршруты загрузок, логин и пароль прокси, cookies, Activity и бэкапы. [Руководство по развёртыванию](docs/ru/deployment_guide_agents.md) описывает systemd, Docker, обновление с проверкой контрольной суммы и команды бэкапа и восстановления через CLI.

[Руководство по Telegram-боту](docs/ru/telegram.md) описывает настройку, привязку, команды и уведомления.

Бэкапы включают конфигурацию, состояние БД, обложки и опционально секреты. Скачанные медиафайлы не включаются. При восстановлении пути хранилища и порт целевого сервера сохраняются по умолчанию.

Для обновления Docker скачайте образ и пересоздайте контейнер:

```bash
docker compose pull
docker compose up -d
```

Публичные `/health/live` и `/health/ready` проверяют доступность процесса и готовность БД. Подробнее — в [руководстве по мониторингу](docs/ru/monitoring_uptime_kuma.md).

## Расширения для браузеров

- **Firefox:** [Скачайте подписанное расширение Podsync Share (`.xpi`)](https://github.com/tatarinovms/podsync/releases/download/v2.28.1/924c9395d5e947a39fac-1.0.7.xpi), откройте его в Firefox и подтвердите установку. См. [руководство](extensions/podsync-firefox/README.md).
- **Chrome:** [Скачайте Podsync Share для Chrome (`.zip`)](extensions/podsync-chrome-1.0.7.zip?raw=true) и распакуйте архив. На странице `chrome://extensions` включите **Режим разработчика**, нажмите **Загрузить распакованное расширение** и выберите папку с `manifest.json`. См. [руководство](extensions/podsync-chrome/README.md).

В **Connection settings** укажите URL API Podsync (например, `https://podcast.example.com/api/v1`) и данные администратора, затем разрешите доступ к этому серверу. Выберите персональную ленту и отправьте вкладку YouTube, VK Video или Rutube как аудио или видео. Окно покажет название ленты и ID поставленного в очередь эпизода.

## AI-клиенты и MCP

В **Access & integrations → MCP** можно получить конфигурацию для **OpenCode v2**, **Hermes Agent** или **Codex**. Проверка подключения отправляет авторизованный запрос MCP `initialize` из браузера; подключение AI-клиента нужно проверить отдельно.

Podsync поддерживает stdio (`podsync --config config.toml --mcp`), прямой HTTP JSON-RPC на `/mcp` и SSE на `/mcp/sse`. Для локальных конфигураций бинарный файл и конфиг должны находиться на компьютере клиента.

OpenCode и Codex обнаруживают проектный [скилл Podsync](.agents/skills/podsync/SKILL.md). Для Hermes скопируйте папку скилла в `~/.hermes/skills/podsync/`. Скилл даёт инструкции; MCP настраивается отдельно.

Примеры, список инструментов и диагностика подключения — в [руководстве по MCP](docs/ru/mcp.md).

MCP также предоставляет ресурсы логов, статуса синхронизации и ошибок, а промпт `diagnose_download_errors` предлагает исправления прокси/cookies по доступной истории за последние 24 часа.

## Разработка

Установите Go версии из [go.mod](go.mod), yt-dlp и ffmpeg. В папке исходников создайте [минимальный `config.toml`](#1-создайте-configtoml), затем выполните:

```bash
make build
./bin/podsync --config config.toml
```

Архитектура, тесты, правила UI и выпуск релизов описаны в [документации разработчика](docs/dev/README.md) и [русском указателе](docs/ru/development.md). Правила репозитория — в [AGENTS.md](AGENTS.md).

## Документация

| Тема | Руководства |
|---|---|
| Установка и управление | [Развёртывание](docs/ru/deployment_guide_agents.md) · [Web Admin / API](docs/ru/web_admin.md) · [Мониторинг](docs/ru/monitoring_uptime_kuma.md) |
| Библиотека | [Персональные ленты](docs/ru/personal-feeds.md) · [Аудиокниги](docs/ru/audiobooks.md) |
| Правила загрузки | [Фильтры эпизодов](docs/ru/filters.md) · [Расписание cron](docs/ru/cron.md) |
| Ключи провайдеров | [YouTube](docs/ru/how_to_get_youtube_api_key.md) · [VK Video](docs/ru/how_to_get_vk_token.md) · [Vimeo](docs/ru/how_to_get_vimeo_token.md) |
| Автоматизация | [MCP](docs/ru/mcp.md) · [Telegram-бот](docs/ru/telegram.md) · [Скилл агента](.agents/skills/podsync/SKILL.md) |
| Справочники | [Конфигурация](config.toml.example) · [Разработка](docs/dev/README.md) |

## Лицензия

[MIT](LICENSE).
