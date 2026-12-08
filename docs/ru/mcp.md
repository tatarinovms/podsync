# Сервер Model Context Protocol (MCP) в Podsync

[English](../mcp.md) | **Русский**

Podsync включает встроенный сервер **MCP (Model Context Protocol)**, позволяющий автономным AI-ассистентам и агентам (**OpenCode**, **Hermes Agent / Nous Hermes**, **Claude Desktop**, **Cursor**, **Cline**, **Antigravity**) напрямую отслеживать состояние подкастов, управлять лентами, перезапускать загрузки и анализировать ошибки.

---

## 1. Обзор и архитектура

Сервер MCP работает в двух взаимозаменяемых режимах:

```
┌────────────────────────────────────────────────────────┐
│                  AI-агент / Ассистент                  │
│  (OpenCode / Hermes / Claude Desktop / Cursor / Cline) │
└───────────────────────┬────────────────────────────────┘
                        │
         ┌──────────────┴──────────────┐
         │                             │
   [1. Режим Stdio]             [2. Удалённый режим SSE]
   `podsync --mcp`             `http://<host>:8080/mcp/sse`
         │                             │
         ▼                             ▼
┌──────────────────┐          ┌──────────────────┐
│ Auto-Proxy /     │          │ Веб-сервер       │
│ Хранилище Badger │          │ HTTP Podsync     │
└──────────────────┘          └──────────────────┘
```

1. **Режим Stdio (`podsync --mcp`)**: Запускается локально на машине через стандартные потоки ввода/вывода (stdin/stdout).
   - **Auto-Proxy**: При запуске утилита проверяет `http://localhost:<server.port>/health/ready`. Если сервис отвечает, CLI передаёт JSON-RPC напрямую в `POST /mcp` основного экземпляра с Basic Auth из `[server.admin]`. Все 34 инструмента, включая шесть инструментов персональных лент, ресурсы, промпты и ответ инициализации обслуживает этот экземпляр. Поведение stdio и прямого HTTP MCP совпадает; отдельная реализация personal-инструментов через REST не требуется. Это также предотвращает конфликты блокировки базы BadgerDB (`resource temporarily unavailable`).
   - **Ограничения**: Автопрокси опрашивает только локальный порт `http://localhost:<server.port>`. Он не поддерживает TLS (HTTPS), внешние доменные имена и префиксы reverse-proxy (например, `/podsync/`). Если сервис работает за обратным прокси или на удалённом сервере, используйте **Remote HTTP Mode**.
   - **Автономный режим (Standalone)**: Если на `localhost:<server.port>` сервис не обнаружен, утилита открывает базу данных напрямую на чтение/запись.
2. **Удалённый режим SSE (`/mcp/sse`)**: Встроен непосредственно в веб-сервер Podsync. Позволяет агентам на других серверах, в Docker-контейнерах или за reverse-proxy (Nginx/Traefik с HTTPS) безопасно подключаться по HTTP/HTTPS с базовой авторизацией.

Ответ `initialize` возвращает версию обслуживающей сборки в `serverInfo.version`
(`dev`, если версия не задана). В режиме прокси это версия работающего демона,
даже если stdio-клиент собран с другой версией.

---

## 2. Справочник инструментов (Tools Reference)

MCP-сервер предоставляет 34 специализированных инструмента:

Для полного списка библиотеки вызывайте оба инструмента: `list_feeds` для каналов
и аудиокниг и `list_personal_feeds` для персональных лент. Пустой результат одного
из них не означает, что вся библиотека пуста.

### Мониторинг и статус
| Имя инструмента | Аргументы | Описание |
|---|---|---|
| **`get_sync_status`** | `{}` | Общий срез состояния системы: активные ленты, расписание cron, следующие запуски, загрузки за последние 24ч, активные ошибки и свободное место на диске. |
| **`get_download_errors`** | `feed_id` *(опц)*, `limit` *(опц, по умолч: 20)* | Список неудачных загрузок с очищенными диагностическими причинами (детект ботов, 429 rate limit, приватные видео) и рекомендациями. |
| **`get_recent_downloads`** | `feed_id` *(опц)*, `limit` *(опц, по умолч: 10)* | Список последних успешно загруженных эпизодов с размерами файлов, датами публикации и прямыми ссылками. |
| **`get_system_stats`** | `{}` | Метрики экземпляра в реальном времени: потребление RAM, место на диске (`data_dir`), доступность `yt-dlp` и `ffmpeg`. |
| **`get_podsync_update`** | `{}` | Проверить последний GitHub Release и возможность установить его в нативной установке. |
| **`update_podsync`** | `{}` | Установить последний проверенный GitHub Release и перезапустить нативный процесс Podsync. В Docker вернётся статус недоступности. |
| **`get_system_logs`** | `level` *(опц)*, `search` *(опц)*, `feed_id` *(опц)*, `limit` *(опц, по умолч: 50)* | Выборка системных логов из кольцевого буфера памяти с фильтрацией по уровню, тексту или ленте. |
| **`create_system_backup`** | `path` *(обяз)*, `include_secrets` *(опц, по умолч: true)* | Создать переносимый `.tar.gz` бэкап по пути на сервере: конфигурация, согласованный поток Badger и обложки без скачанных медиа. |
| **`get_backup_info`** | `path` *(обяз)* | Проверить и просмотреть manifest бэкапа без изменения экземпляра. |

### Управление лентами
| Имя инструмента | Аргументы | Описание |
|---|---|---|
| **`list_feeds`** | `{}` | Список всех настроенных подкаст-лент, количество эпизодов, общий объём и публичные URL. |
| **`get_feed`** | `feed_id` *(обяз)* | Детальные метаданные ленты со списком всех эпизодов и их статусами (`downloaded`, `new`, `error`). |
| **`add_feed`** | `url` *(обяз)*, `format`, `quality`, `page_size`, `update_period`, `language` | Добавить источник YouTube/VK Video/Rutube/Vimeo/SoundCloud, обычную Podcast RSS-ленту или страницу Apple Podcasts с автоматической записью в `config.toml`. |
| **`delete_feed`** | `feed_id` *(обяз)*, `delete_files` *(опц, по умолч: false)* | Удалить ленту и опционально стереть скачанные файлы с диска. |
| **`update_feed`** | `feed_id` *(обяз)* | Запустить немедленный цикл проверки и скачивания для указанной ленты. |
| **`update_all_feeds`** | `{}` | Запустить немедленную проверку и скачивание для всех настроенных лент одновременно. |
| **`update_feed_config`** | `feed_id` *(обяз)*, `cron_schedule`, `format`, `quality`, `page_size`, `keep_last`, `max_height`, `playlist_sort`, `private_feed`, `language` | Обновить параметры ленты с сохранением в `config.toml` (неуказанные поля сохраняются). Аудиокниги cron не используют. |
| **`retry_episode`** | `feed_id` *(обяз)*, `episode_id` *(обяз)* | Сбросить ошибку эпизода, чтобы Podsync попытался скачать его заново. |

### Загрузчик и аутентификация
| Имя инструмента | Аргументы | Описание |
|---|---|---|
| **`get_downloader_config`** | `{}` | Путь к бинарнику yt-dlp, кастомный бинарник, версия, статус автообновления, таймаут, cookies и прокси. |
| **`update_downloader_config`** | `timeout`, `proxy`, `cookies_from_browser`, `language`, `custom_binary`, `self_update` | Обновить параметры yt-dlp, прокси, предпочитаемый язык аудио, переопределение бинарника или автообновление. |
| **`get_network_config`** | `{}` | Получить пользовательские DNS-серверы для API провайдеров и RSS-метаданных. |
| **`update_network_config`** | `dns_servers` *(обяз., массив строк)* | Установить IP-адреса DNS-серверов; передайте `[]`, чтобы вернуть системный DNS. |
| **`test_downloader`** | `url` *(опц)* | Протестировать извлечение метаданных yt-dlp по URL для проверки cookies и сетевого подключения. |
| **`get_tokens`** | `{}` | Статус API-токенов (маскированы в целях безопасности) для YouTube, VK Video, Rutube, Vimeo и SoundCloud. |
| **`update_tokens`** | `provider` *(обяз)*, `tokens` *(обяз)* | Обновить токены провайдера (поддерживается массив токенов для round-robin ротации). |
| **`delete_tokens`** | `provider` *(обяз)*, `index` *(опц)* | Удалить отдельный токен по индексу или очистить все токены указанного провайдера. |

### Управление персональными лентами
| Имя инструмента | Аргументы | Описание |
|---|---|---|
| **`list_personal_feeds`** | `{}` | Список всех персональных лент, количество эпизодов, общий объём и публичные URL. |
| **`get_personal_feed`** | `feed_id` *(обяз)* | Метаданные ленты и список всех эпизодов (со статусом, исходным URL/файлом и медиа-ссылкой). |
| **`create_personal_feed`** | `title` *(обяз)*, `description`, `cover_art`, `playlist_sort`, `private_feed` | Создать новую персональную ленту. |
| **`add_personal_episode`** | `feed_id` *(обяз)*, `url` *(опц)*, `file_path` *(опц)*, `title` *(опц)*, `format` *(опц: audio/video/auto)*, `quality` *(опц: high/low)*, `max_height` *(опц: 480/720/1080)* | Добавить эпизод в персональную ленту по ссылке (YouTube, VK, Rutube, прямая аудио/видео ссылка) или пути к файлу на сервере. |
| **`delete_personal_episode`** | `feed_id` *(обяз)*, `episode_id` *(обяз)* | Удалить эпизод из персональной ленты и очистить занятое дисковое пространство. |
| **`rename_personal_episode`** | `feed_id` *(обяз)*, `episode_id` *(обяз)*, `title` *(обяз)* | Переименовать эпизод в персональной подкаст-ленте. |

### Управление аудиокнигами
| Имя инструмента | Аргументы | Описание |
|---|---|---|
| **`list_audiobook_dirs`** | `{}` | Список папок в хранилище аудиокниг: количество глав, суммарный размер, наличие обложки и статус привязанной ленты. |
| **`import_audiobook`** | `dir_name` *(обяз)*, `feed_id`, `title`, `author`, `description` | Импортировать локальную директорию аудиокниги в последовательную ленту (Podcast 2.0 / Apple Podcasts serial format). Аудиокниги cron не используют. |
| **`delete_audiobook_dir`** | `dir_name` *(обяз)* | Удалить папку аудиокниги и все её файлы с диска (а также отвязать подкаст-ленту). |

### Ресурсы и подсказки (Resources & Prompts)
- **`podsync://feeds`**: Снимок всех лент в формате JSON.
- **`podsync://system`**: Диагностика системы, потребление ресурсов и пути к бинарникам.
- **`podsync://tokens`**: Текущие конфигурации токенов и источники (ENV vs config.toml).
- **`diagnose_podsync`**: Комплексная диагностика экземпляра (недостающие токены, ошибки скачивания, системные утилиты).
- **`summarize_library`**: Сводный отчёт по библиотеке подкастов, занятому пространству и рекомендациям.

- **`podsync://logs`**: Последние 200 записей логов из памяти; история может быть неполной.
- **`podsync://status`**: Расписания синхронизации, счётчики загрузок и ошибок, свободное место.
- **`podsync://errors`**: Последние 100 текущих ошибок загрузки с временем и рекомендациями.
- **`diagnose_download_errors`** (необязательный `feed_id`): Анализ ошибок за последние 24 часа с рекомендациями по прокси/cookies. Включает до 100 текущих ошибок и 200 предупреждений/ошибок из логов до фильтрации по времени, отдельно показывает ошибки без известного времени и указывает неполноту истории. Использует время ошибки, а не публикации. Не меняет настройки и не перезапускает загрузки.

Читайте ресурсы через `resources/read` с параметром `uri`; получите шаблон через `prompts/get` с `{"name":"diagnose_download_errors","arguments":{"feed_id":"MY_FEED"}}`. Для анализа всех лент опустите `arguments`. Доступно через stdio, HTTP и SSE с общими обработчиками сервера.

---

## 3. Подключение и интеграция с клиентами MCP

### Вариант A: OpenCode v2

Настройка осуществляется в файле `opencode.json` (или `opencode.jsonc`) в корне проекта или глобально в `~/.config/opencode/opencode.json`.

#### Режим Remote HTTP (для работающего сервиса)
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

#### Режим Local Stdio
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

Проверка списка инструментов в OpenCode:
```bash
opencode mcp list
```

---

### Вариант B: Hermes Agent

Добавьте в `~/.hermes/config.yaml`:

```yaml
mcp_servers:
  podsync:
    command: "/opt/podsync/bin/podsync"
    args: ["--config", "/etc/podsync/config.toml", "--mcp"]
```

### Вариант C: Codex

Добавьте в `~/.codex/config.toml`:

```toml
[mcp_servers.podsync]
command = "/opt/podsync/bin/podsync"
args = ["--config", "/etc/podsync/config.toml", "--mcp"]
```

Пути должны существовать на компьютере клиента. OpenCode v2 и Codex обнаруживают скилл проекта в `.agents/skills/podsync/SKILL.md`. Для Hermes скопируйте папку скилла в `~/.hermes/skills/podsync/`. Скилл не заменяет настройку MCP.

## 4. Проверка работоспособности

### Тестирование через curl (JSON-RPC)
Проверить работу сервера MCP по протоколу HTTP можно напрямую:

```bash
# Инициализация и проверка serverInfo.version (подставьте свой порт и учётные данные)
curl -u admin:secretpassword -X POST http://localhost:8080/mcp \
  -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"diagnostic","version":"1.0"}}}'

# Вызов get_sync_status
curl -u admin:secretpassword -X POST http://localhost:8080/mcp \
  -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_sync_status","arguments":{}}}'

# Вызов get_download_errors
curl -u admin:secretpassword -X POST http://localhost:8080/mcp \
  -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_download_errors","arguments":{"limit":5}}}'

# Вызов get_recent_downloads
curl -u admin:secretpassword -X POST http://localhost:8080/mcp \
  -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"get_recent_downloads","arguments":{"limit":5}}}'

# Персональные ленты запрашиваются отдельно от каналов
curl -u admin:secretpassword -X POST http://localhost:8080/mcp \
  -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"list_personal_feeds","arguments":{}}}'
```

### Диагностика старых stdio-клиентов

Если stdio возвращает `personal feeds service is not enabled`, а прямой запрос
в `POST /mcp` показывает персональные ленты, обновите бинарник из поля `command`
в настройках клиента и перезапустите MCP-подключение. Старые клиенты создавали
локальный MCP-сервер поверх REST-прокси без сервиса персональных лент. Обновлённые
клиенты передают весь обмен MCP работающему серверу.

Если `serverInfo.version` всё ещё содержит старую захардкоженную версию, обновите
и перезапустите также основной сервер, затем переподключитесь и повторите
`initialize`. При проксировании возвращается версия основного сервера. Ответ 401
означает, что нужно проверить Basic Auth в `[server.admin]`; это не признак пустой
библиотеки.

### Навык для AI-агентов (Agent Skill)
Готовое описание навыка для агентов размещено в:
- [`.agents/skills/podsync/SKILL.md`](../../.agents/skills/podsync/SKILL.md)
