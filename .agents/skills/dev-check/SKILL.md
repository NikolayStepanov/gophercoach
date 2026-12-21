---
name: dev-check
description: Локальная проверка, отладка и скриншоты GopherCoach на изолированном стенде без Docker и без изменения рабочих данных
whenToUse: Когда нужно запустить проект локально, проверить изменения через smoke-тесты или скриншоты, отладить Windows/MSYS-окружение или запушить изменения в GitHub
---

# Локальная проверка и отладка GopherCoach

Используй готовые скрипты из `scripts/` вместо ручного запуска процессов, создания тестовых БД и очистки временных файлов.

## Основной цикл проверки

1. `make check` — обязателен перед завершением любой задачи: `gofumpt -l`, `golangci-lint config verify`, `golangci-lint run --config golangci.yml`, `go vet`, `go test -race -cover ./...`, `govulncheck -mode=binary`.
2. `make smoke` — сквозная проверка за ~10 секунд на временном стенде со свободными портами: вход студентов, вкладки и KaTeX, чат, отправка `wrong_sign.go` (`failed`) и `correct.go` (`passed`), контроль понимания, панель преподавателя, оценка, `report.md`, `/report` в боте. Временный стенд удаляется автоматически.
3. При изменении UI (`internal/web/...`) — `make screenshots` и обязательно просмотри полученные PNG через инструмент чтения изображений (вёрстка, переполнение блоков, видимость вкладок).

## Изолированный стенд для ручной отладки

```bash
make dev-up                 # порты 18080/18081, mock LLM, временные SQLite и results
bash scripts/dev-up.sh --port 0 --bot-port 0   # свободные порты
bash scripts/smoke.sh --dir <DEV_DIR>          # прогнать smoke против поднятого стенда
bash scripts/screenshot.sh --dir <DEV_DIR> --seed
bash scripts/dev-down.sh --dir <DEV_DIR> --clean
```

- `dev-up.sh` печатает `DEV_DIR`, коды двух студентов (`SL-XXXXXX`), токен преподавателя и пишет `<DEV_DIR>/state.env`.
- Стенд не трогает `./data`, `./results`, `.env` и Docker-тома. Не запускай проверки против рабочей БД пользователя без явного запроса.
- Dev-симулятор бота управляется через TCP-порт из `BOT_CMD_PORT` (`printf '/report %s\n' "$STUDENT_CODE" > /dev/tcp/127.0.0.1/$BOT_CMD_PORT`), а не через stdin: нативный Windows-бинарник Go не читает MSYS FIFO.

## Особенности Windows / Git Bash

- Всегда подключай `scripts/env.sh` (или используй цели `Makefile`, где он уже подключён): MSYS `make` сбрасывает `USERPROFILE` и подменяет `HOME` на `/home/<user>`, из-за чего Git `cygpath` ломает пути с `Access is denied`.
- Нативным бинарникам (Go, Python, Chrome) передавай пути через `to_native_path`, а не MSYS-пути `/tmp/...`.
- Сторонних Python-пакетов (`playwright`, `websocket-client`) нет: скриншоты делаются через `scripts/cdp_screenshot.py` на стандартной библиотеке Python.
- GitHub CLI на Windows может быть не в `PATH`: `"/c/Program Files/GitHub CLI/gh.exe"`.

## GitHub и CI/CD

- Не коммить `.env`, `data/`, `results/<id>/`, `bin/`, логи и временные каталоги стендов.
- После `git push` не жди завершения job `Build and publish Docker images` в GHCR: достаточно локального `make check` (и при необходимости job `Lint, test and vulnerability scan`). Полное ожидание CD требуется только при изменении `Dockerfile`, `docker-compose.yml` или релизных флагов сборки.
- Для обновления локальных Docker-контейнеров до свежих образов: `docker compose pull && docker compose up -d` (или `docker compose up -d --build` при локальной сборке).
