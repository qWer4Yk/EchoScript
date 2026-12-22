# EchoScript

[![CI](https://github.com/qWer4Yk/EchoScript/actions/workflows/ci.yml/badge.svg)](https://github.com/qWer4Yk/EchoScript/actions/workflows/ci.yml)
![Go](https://img.shields.io/badge/Go-1.27-00ADD8?logo=go&logoColor=white)
![Wails](https://img.shields.io/badge/Wails-v2-DF0000)
![License](https://img.shields.io/badge/License-MIT-green)

**EchoScript** — кроссплатформенное десктопное приложение (Linux, Windows, macOS) на **Go + Wails v2 + Vite/JS** для полностью локальной транскрибации речи, извлечения аудио из видео и генерации саммари без отправки данных в облако.

---

## Возможности

- **Локальное распознавание речи (Whisper / `whisper.cpp`):**
  - Автоматический bootstrap: загрузка `whisper-cli` (CPU / Vulkan), `ffmpeg` и GGML-моделей (`tiny`, `base`, `small`, `medium`, `large-v3`, `large-v3-turbo`) с проверкой свободного места на диске и валидацией **SHA-256** хешей.
  - Прогресс транскрибации в реальном времени с потоковым выводом сегментов и оценкой оставшегося времени.
  - Экспорт в `TXT`, `SRT`, `VTT` и `segments.json` с разметкой дикторов и встроенным редактором.
- **Видео → MP3 и пакетная обработка:**
  - Конвертация `MP4 / MKV / AVI / MOV / WEBM` в `MP3` через `ffmpeg` с отслеживанием прогресса.
  - Очередь обработки нескольких файлов и фоновый **Inbox Watcher** для автоматической транскрибации новых аудиофайлов.
  - Пользовательские post-hook команды (`ECHOSCRIPT_BASE`, `ECHOSCRIPT_FILE`).
- **Локальный аудиоплеер и запись с микрофона:**
  - Встроенный loopback HTTP-сервер (`127.0.0.1` + случайный 128-битный токен) для воспроизведения аудио в WebKitGTK/WebView с синхронизированной подсветкой сегментов и waveform.
  - Запись голоса с микрофона (`pulse` / `dshow` / `avfoundation`).
- **Саммаризация и ключевые слова:**
  - Интеграция с локальной LLM через **Ollama** (`/api/tags`, `/api/generate`) + автономный rule-based fallback-алгоритм извлечения ключевых предложений и слов при отсутствии Ollama.
- **Системный трей и управление процессами:**
  - Реестр активных дочерних процессов (`whisper-cli`, `ffmpeg`, хуки) с гарантированным завершением при выходе и поддержкой `systemd-inhibit` на Linux.

---

## Архитектура

```mermaid
flowchart LR
    UI["Vite + Vanilla JS UI"] <-->|Wails IPC & Events| App["Go Backend (App)"]
    App -->|exec.CommandContext| FF["ffmpeg (16kHz WAV / MP3)"]
    App -->|exec.CommandContext + progress| WH["whisper-cli (GGML CPU/Vulkan)"]
    App -->|127.0.0.1 + token| HTTP["Local Audio Server"]
    App -->|HTTP /api/generate| OL["Ollama (или Local Fallback)"]
    App -->|Config / History / Models| FS["~/.config/EchoScript"]
```

---

## Стек

- **Backend:** Go 1.27, [Wails v2](https://wails.io/), `fyne.io/systray`, `gopsutil/v3`, `ulikunitz/xz`
- **Frontend:** Vite, Vanilla JavaScript (ES Modules), CSS
- **Local AI & Media:** `whisper.cpp` (`whisper-cli`), `ffmpeg`, Ollama

---

## Быстрый старт

### Требования (Linux / Ubuntu / Debian)
```bash
sudo apt-get update
sudo apt-get install -y libgtk-3-dev libwebkit2gtk-4.1-dev libayatana-appindicator3-dev pkg-config ffmpeg
```

### Сборка и запуск
```bash
# 1. Сборка фронтенда и бинарника (тег webkit2_41 обязателен для Linux)
make build

# 2. Запуск собранного приложения
./build/bin/EchoScript
```

### Тестирование и проверки
```bash
# Сборка фронтенда (требуется для go:embed all:frontend/dist)
cd frontend && npm ci && npm run build && cd ..

# Статический анализ и тесты с детектором гонок
go vet -tags webkit2_41 ./...
go test -v -race -tags webkit2_41 ./...
```

### Сборка `.deb` пакета (Linux amd64)
```bash
make deb
```

---

## Лицензия

[MIT](LICENSE)
