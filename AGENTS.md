# AGENTS.md — инструкции для ИИ-агентов, работающих с репозиторием

## 1. Назначение проекта

Учебный мультиагентный ИИ-помощник для практических занятий по алгоритмам ИИ на Go (MVP: лабораторная «Градиентный спуск»). Студент получает псевдонимный идентификатор в MAX-боте, входит в веб-интерфейс со своим API-ключом LLM (кроме демонстрационного `mock`-режима), отправляет Go-код на автоматическую проверку `go test` и получает наводящие подсказки от ИИ-агентов. Преподаватель просматривает отчёты и выставляет оценки.

Подробное описание концепции — в `Описание проекта ИИ-агента.md`, критерии качества — в `materials/criteria.md`.

## 2. Архитектура и границы модулей

- `cmd/server` — HTTP-сервер: веб-интерфейс (`html/template` + асинхронный JSON API `/api/v1/...`), запуск проверок, мультиагентная система, генерация отчётов.
- `cmd/maxbot` — отдельный бот MAX: выдача и привязка `student_code` (`SL-XXXXXX`) к аккаунту MAX, команды преподавателя `/who` и `/report`, внутренний эндпоинт проверки ID. Не содержит ИИ-логики. Работает в режиме long polling (разработка) или вебхука `MAX_WEBHOOK_URL`/`MAX_WEBHOOK_SECRET` (продакшен, порт `MAXBOT_WEBHOOK_ADDR`); к `platform-api2.max.ru` обращается только с доверенным корнем Минцифры (`configs/certs/russian_trusted_root_ca.pem`, `MAX_ROOT_CA_PATH`).
- `internal/tasks` — реестр заданий (секции `lab` | `training` | `contest`, режимы проверки `functions` | `stdio`). Материалы заданий читаются с диска из каталога `TASKS_DIR` (env, по умолчанию `./testdata/tasks` — демо-фикстуры): `<id>/meta.yaml`, `task.md`, `template.go`; для `functions` — `solution_test.go` (+ опционально `theory.md`), для `stdio` — `tests/N` + `tests/N.a` и эталон `reference.go`. Файлы заданий не встраиваются в бинарник; изменения подхватываются перезапуском сервера.
- `internal/runner` — стадийный пайплайн проверки посылки с вердиктами в стиле контест-платформ: AST-валидация (бан опасных импортов по префиксам: `net`, `net/*`, `crypto/tls`, `C`, `os/exec`, `syscall`, `unsafe`, `plugin`, `os/signal`) → студенческий линтер (блокирующий, вердикт `lint_failed`; ошибки `typecheck` пропускаются на компиляцию) → компиляция (`go build`, вердикт `compile_error`) → тесты (`go test -json` для `functions`, прогон бинарника по тестам «вход/вывод» для `stdio` со сравнением `exact` / `multiset` и валидаторами `robots`, `marks` из `validators.go`). Падение этапа останавливает следующие. К WA-попытке прикрепляются исходники только упавших Test-функций (functions) или вход/ожидаемый/фактический вывод упавших тестов (stdio); panic/ненулевой код возврата → `runtime_error`, лимит времени → `timeout`. Реализации: `LocalRunner` (только для разработки, код исполняется на хосте) и `DockerRunner` (прод: `--network none`, лимиты памяти/CPU/pids, одноразовый контейнер). Внутренние строки статусов (`passed`, `failed`, …) в БД не переименовываются; отображение — через `VerdictCode`/`VerdictLabel` (OK/WA/CE/TL/RE/LF/RJ/CH/IE).
- `internal/privacy` — обязательная очистка ПДн и идентификаторов перед отправкой текста в LLM.
- `internal/llm` — единый интерфейс `LLMClient`, `SessionFactory` (потокобезопасный LRU-кэш клиентов сессий в памяти, валидация ключа при входе), пресеты провайдеров (`gigachat`, `cloudru`, `yandex`, `openai` — у каждого свой base URL, модель и схема авторизации `Bearer`/`Api-Key`) и `mock`.
- `internal/agent` — Оркестратор (асинхронно догоняет посылку: пайплайн раннера → подсказка/контроль понимания; посылки студента по задаче сериализуются), Обучающий агент, Агент подсказок, Агент контроля понимания, фильтр утечек кода (`guardrail`, эталоны — per-задача из `reference.go` в `TASKS_DIR`, без эталона — запасной эвристический режим).
- `internal/storage` — SQLite (`modernc.org/sqlite`, без CGO): основная БД (`gophercoach.db`) и БД бота (`maxbot.db`).
- `internal/report` — генерация Markdown-отчётов в `results/` по шаблону `samples/report.md`.
- `internal/web` — только представление: шаблоны, CSS, клиентский JS и локальные vendor-библиотеки (CodeMirror, Highlight.js, KaTeX), встраиваемые через `embed.FS`.
- Рендеринг Markdown (условие задания и ответы агентов в чате) выполняется только на сервере через `goldmark` (`internal/server/markdown.go`, включая LaTeX `$...$` и `$$...$$` для KaTeX). Сырой HTML и опасные ссылки экранируются; ввод студента в чате выводится через `textContent`, без `innerHTML`.

## 3. Тулчейн и команды

- **Go 1.27.5** (фиксируется в `go.mod`, тулчейн переключается через `GOTOOLCHAIN=auto`).
- Линтеры: `golangci-lint` v2.15.0+, `gofumpt`, `govulncheck`, `staticcheck`.

Основные команды (через `Makefile`):

```bash
make check        # gofumpt -l + проверка конфигов + golangci-lint + go vet + go test -race -cover + govulncheck -mode=binary
make lint         # golangci-lint run --config golangci.yml ./...
make fmt          # gofumpt -w .
make test         # go test -race -cover ./...
make build        # сборка bin/server и bin/maxbot
make run-server   # локальный запуск сервера
make run-maxbot   # локальный запуск MAX-бота (dev-симулятор)
make docker-up    # сборка и запуск server + maxbot в Docker
make docker-down  # остановка контейнеров
```

Перед завершением любой задачи `make check` должен проходить без ошибок.

После `git push` не нужно ждать завершения job `Build and publish Docker images` в GitHub Actions: достаточно локального `make check` и (при необходимости) прохождения job `Lint, test and vulnerability scan` на GitHub. Полный прогон CD с ожиданием публикации образов в GHCR нужен только при изменениях `Dockerfile`, `docker-compose.yml` или релизных флагов сборки.

Вспомогательные скрипты для локальной проверки (используй их вместо ручного запуска процессов и ручной очистки ПДн/БД):

```bash
make dev-up       # изолированный стенд на портах 18080/18081 (mock LLM, временные SQLite, 2 студента SL-XXXXXX, преподаватель 9999)
make smoke        # сквозная проверка API + отчётов + бота на временном стенде (свободные порты, автоочистка)
make screenshots  # скриншоты страниц студента и преподавателя в headless Chrome через scripts/cdp_screenshot.py
bash scripts/dev-down.sh --dir <путь_из_dev-up> --clean  # остановка стенда и удаление временного каталога
```

- `scripts/env.sh` — общий источник путей кэша Go для Windows/MSYS и поиска Chrome/Python; подключается в `Makefile` и `scripts/check.sh`.
- `scripts/dev-up.sh` / `scripts/dev-down.sh` — поднятие и остановка изолированного стенда (не трогают `./data`, `./results`, `.env` и Docker-тома).
- `scripts/smoke.sh` — проверка входа, вкладок, чата, отправки решений из `testdata/gradient_descent/`, панели преподавателя, оценки, `report.md` и `/report` в боте.
- `scripts/screenshot.sh` + `scripts/cdp_screenshot.py` — скриншоты страницы входа и авторизованных страниц через CDP на стандартной библиотеке Python (без `pip`-зависимостей).

Проектные скиллы для ИИ-агентов лежат в `.agents/skills/`: `dev-check` (стенд, smoke, скриншоты, Windows/MSYS, CI/CD), `golang-dev` (Go 1.27 и строгий `golangci.yml`), `max-messenger` (Bot API MAX, вебхуки, Go-клиенты, MAX Bridge, TLS Минцифры), `review` (ревью перед коммитом).

## 4. Конфигурации линтеров

- `golangci.yml` (корень) — строгий конфиг для кода **самого проекта**. Не переименовывать и не изменять без явного запроса; вызывать только с `--config golangci.yml`.
- `configs/student_golangci.yml` — мягкий учебный конфиг для **решений студентов** (`govet`, `staticcheck` без `ST*`, `ineffassign`, `wastedassign`, `unused`, `unconvert`, `predeclared`, `depguard`, `revive`, `misspell`). По умолчанию замечания блокируют пайплайн до исправления (вердикт `lint_failed`, флаг `STUDENT_LINT_BLOCKING=false` возвращает рекомендательный режим).

## 5. Обязательные правила безопасности и приватности

1. **Никаких ПДн в LLM:** любой текст, уходящий в `LLMClient`, обязан пройти через `privacy.Sanitize`. В промпты запрещено включать `student_code`, MAX `user_id`, имена, логины и профили студентов.
2. **Никаких готовых решений студенту:** любой ответ LLM студенту обязан пройти через `agent/guardrail`. Агенты объясняют теорию, задают наводящие вопросы и дают поэтапные подсказки, но не выдают реализацию функций задания.
3. **Тесты — единственный арбитр:** технический зачёт (вердикты `passed` / `failed` / `compile_error` / `timeout` / `runtime_error` / `lint_failed` / `rejected` / `internal_error`, отображаемые как OK/WA/CE/TL/RE/LF/RJ/IE, плюс `checking`/CH для посылки в работе) определяется только `internal/runner`, никогда — мнением LLM.
4. **Валидация студенческого кода:** перед запуском проверяются размер файла, сигнатуры функций и запрещённые импорты (бан по префиксам `net/*`, `crypto/tls`, cgo, `os/exec`, `syscall`, `unsafe`, `plugin`, `os/signal`); обязательны таймауты и ограничение параллелизма проверок. Защита — два слоя: AST-правила + Docker-песочница (`--network none`, лимиты памяти/CPU/pids); `LocalRunner` исполняет код на хосте и подходит только для разработки. `POST /tasks/{id}/submit` асинхронный: сразу возвращает попытку со статусом `checking`, фоновая горутина оркестратора догоняет этапы и ответ агента; фронтенд поллит `GET /state`.
5. **Внутренние эндпоинты:** `/api/v1/internal/...` и `/internal/...` доступны только с заголовком `X-Internal-Token` и не публикуются наружу. Вебхук бота `/webhook` защищён секретом заголовком `X-Max-Bot-Api-Secret` (сравнение в постоянном времени; встроенная проверка клиента MAX не используется напрямую). Проверку TLS для `platform-api2.max.ru` нельзя отключать — только добавлять корень Минцифры в доверенные.
6. **Секреты заданий не в репозитории:** тесты контеста (`tests/N`, `tests/N.a`) и эталонные решения (`reference.go`, `solution.go`, `variants/`) хранятся только на сервере в каталоге `TASKS_DIR`; в git допустимы лишь демо-фикстуры `testdata/tasks/` и публичные материалы (условия, шаблоны, метаданные). `.gitignore` блокирует `materials/**/solution.go`, `materials/**/variants/`, `materials/**/reference.go`; тест `internal/tasks/hygiene_test.go` проверяет дерево репозитория.
6. **Личные API-ключи студентов не хранятся:** ключ передаётся только в `POST /login`, проверяется у провайдера и сохраняется исключительно в зашифрованной (`AES-256-GCM` + HKDF от `SESSION_SECRET`) `HttpOnly`-cookie `gophercoach_llm` и в ограниченном LRU-кэше `SessionFactory` в памяти. Запрещено записывать ключ в SQLite, логи, HTML/JS, отчёты `results/` и промпты LLM; в ошибках ключ маскируется. Оркестратор получает `llm.Client` на время запроса, без хранения ключа в синглтонах.

## 6. Соглашения по коду

- Только стандартная библиотека для алгоритмов в лабораторных работах.
- Обработка ошибок с обёртыванием контекста (`fmt.Errorf("...: %w", err)`), без `panic` в обработчиках.
- Комментарии в коде — только там, где они объясняют нетривиальные ограничения; не добавлять шумовые комментарии.
- Тесты обязательны для новых модулей: раннер проверяется на фикстурах `testdata/`, LLM — через `mock` / `httptest`, HTTP — через `httptest`.
- Не коммитить `.env`, `data/`, `results/<id>/`, бинарники и логи.
