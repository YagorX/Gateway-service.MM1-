# Адаптивная балансировка нагрузки на основе модели M/M/1

Курсовая работа. Стенд для исследования алгоритмов балансировки нагрузки в распределённой
HTTP-системе из 3 backend'ов и одного gateway. Смысл — сравнить классические эвристики
(round robin) с критерием выбора backend, построенным по модели массового обслуживания
M/M/1 и её расширению M/M/1+ с учётом деградации сервера под нагрузкой.

Теоретическая часть содержит вывод стационарной модели и её динамическое расширение
до системы нелинейных ОДУ с анализом устойчивости по Ляпунову (см. презентацию).
В коде реализована стационарная часть — оценка λ, μ, ρ, W в реальном времени и выбор
backend по минимальному ожидаемому времени W с учётом штрафов за концентрацию нагрузки.

## Что внутри

```
backend/      — три экземпляра HTTP-сервера, имитирующие разную "железку"
gateway/      — балансировщик, считает M/M/1 метрики и выбирает backend
loadgen/      — генератор нагрузки с тремя типами запросов (light/medium/heavy)
prometheus/   — конфиг Prometheus (scrape gateway + 3 backend)
grafana/      — provisioning дашбордов и datasource
result_loadgen/ — выходные CSV и JSON суммари экспериментов
```

## Архитектура

```
                 ┌────────────────────┐
                 │      loadgen       │  ─── генерирует λ_total с миксом
                 │  (rps, duration,   │       light/medium/heavy
                 │   request mix)     │
                 └─────────┬──────────┘
                           │ HTTP GET /work?kind=...
                           ▼
                 ┌────────────────────┐
                 │      gateway       │  ─── оценивает per-backend:
                 │  :8090 /work       │       λᵢ, μᵢ, ρᵢ, Wᵢ
                 │       /stats       │       и выбирает backend
                 │       /metrics     │       с минимальным Score
                 └─┬────────┬────────┬┘
                   │        │        │
            backend-1   backend-2  backend-3
            :8081       :8082      :8083
             (fast-     (balanced) (stable)
              sensitive)
                   │        │        │
                   └────┬───┴────┬───┘
                        ▼        ▼
                   /metrics (Prometheus exporter)
                        │
                        ▼
                 Prometheus :9090 ──► Grafana :3000
```

Gateway работает в трёх режимах (флаг `-mode`):

| Режим      | Что делает                                                              |
|------------|-------------------------------------------------------------------------|
| `rr`       | Round robin, без учёта состояния. Базовая точка отсчёта.               |
| `mm1`      | Считает Wᵢ = 1/(μᵢ − λᵢ) и выбирает backend с минимальным W.            |
| `mm1plus`  | M/M/1 + штрафы за trafficShare и за activeRequests. Защита от жадности. |

Каждый backend имеет профиль (`fast-sensitive` / `balanced` / `stable`), который задаёт
base delay и коэффициент деградации `k` — чем больше `k`, тем сильнее backend
замедляется при росте числа активных запросов. Формула задержки в backend:

```
delay = baseDelay × requestWeight × (1 + k × activeRequests) + jitter
```

Это и есть дискретный аналог μ(N) = μ₀ / (1 + k·N) из теории.

## Запуск

### Что нужно

- Go 1.24+ — только для сборки исходников. Если используются готовые .exe из `bin/` — Go не нужен.
- Docker Desktop (для Prometheus + Grafana)
- PowerShell (примеры команд под Windows; на Linux/Mac адаптировать пути)

### Быстрый запуск (готовые .exe + скрипты)

Если в репозитории уже лежит папка `bin/` с собранными бинарниками, можно
запускать всё одной командой через готовые PowerShell-скрипты:

```powershell
# 1. Поднять Prometheus + Grafana
docker compose up -d

# 2. Запустить три backend в фоне
.\start-backends.ps1

# 3. Запустить gateway в нужном режиме (rr / mm1 / mm1plus)
.\start-gateway.ps1 -Mode mm1plus

# 4. Прогнать нагрузочный тест
.\run-loadtest.ps1 -Rps 6 -Duration 30

# 5. Когда всё закончили — остановить всё разом
.\stop-all.ps1
```

PID'ы запущенных процессов сохраняются в `runlogs/backend_pids.json` и
`runlogs/gateway_pid.json`, логи — в `runlogs/*.log`.

### Сборка бинарников из исходников

Если .exe нет (или были обновлены исходники), собрать всё разом:

```powershell
.\build.ps1
```

Скрипт соберёт `bin/backend.exe`, `bin/gateway.exe`, `bin/loadgen.exe` с
флагами `-ldflags "-s -w"` (бинарники без отладочной информации, примерно
~5-10 МБ каждый).

Альтернативно вручную:

```powershell
go build -ldflags "-s -w" -o bin\backend.exe ./backend
go build -ldflags "-s -w" -o bin\gateway.exe ./gateway
go build -ldflags "-s -w" -o bin\loadgen.exe ./loadgen
```

### Ручной запуск (без скриптов)

### Шаг 1. Поднять Prometheus + Grafana

```powershell
docker compose up -d
```

После запуска:
- Prometheus: http://localhost:9090
- Grafana:    http://localhost:3000 (admin / admin)

Дашборд «Coursework Observability» подгрузится автоматически из
`grafana/dashboards/coursework-observability.json`.

### Шаг 2. Запустить три backend

В отдельных окнах PowerShell:

```powershell
# Backend 1 — быстрый, но сильно деградирует под нагрузкой
go run ./backend -name backend1 -profile fast-sensitive -port 8081

# Backend 2 — сбалансированный
go run ./backend -name backend2 -profile balanced -port 8082

# Backend 3 — медленнее, но устойчивый
go run ./backend -name backend3 -profile stable -port 8083
```

Или сразу собрать и запускать бинарники:

```powershell
go build -o bin/backend.exe ./backend
go build -o bin/gateway.exe ./gateway
```

### Шаг 3. Запустить gateway

```powershell
# Базовый режим M/M/1+
go run ./gateway -mode mm1plus -port 8090

# Для сравнения — простой M/M/1 без штрафов
go run ./gateway -mode mm1 -port 8090

# Контрольный round robin
go run ./gateway -mode rr -port 8090
```

Полезные флаги gateway:

| Флаг              | Значение по умолчанию                                | Описание                          |
|-------------------|------------------------------------------------------|-----------------------------------|
| `-port`           | 8090                                                  | Порт gateway                      |
| `-mode`           | rr                                                    | rr / mm1 / mm1plus                |
| `-backends`       | http://localhost:8081,...:8082,...:8083              | CSV-список backend'ов             |
| `-share-alpha`    | 0.12                                                  | Штраф за долю трафика (mm1plus)   |
| `-active-beta`    | 0.03                                                  | Штраф за активные запросы         |

### Шаг 4. Прогнать нагрузку

```powershell
# Базовый эксперимент: 6 rps, 20 секунд, микс 50/30/20
go run ./loadgen `
    -url http://localhost:8090/work `
    -rps 6 `
    -duration 20 `
    -concurrency 20 `
    -mix "light=50,medium=30,heavy=20" `
    -out result_loadgen/run1.csv
```

После прогона создаются два файла:
- `run1.csv` — каждый запрос: тип, статус, latency, выбранный backend
- `run1_summary.json` — агрегаты: throughput, mean, p95, p99, error rate, распределение по backend

### Параметры скриптов

```powershell
# start-gateway.ps1
.\start-gateway.ps1 -Mode rr               # round robin
.\start-gateway.ps1 -Mode mm1              # классический критерий W = 1/(μ-λ)
.\start-gateway.ps1 -Mode mm1plus          # M/M/1 + штрафы (по умолчанию)
.\start-gateway.ps1 -Mode mm1plus -Port 9000

# run-loadtest.ps1
.\run-loadtest.ps1                                          # 6 rps, 20 сек
.\run-loadtest.ps1 -Rps 10 -Duration 60                     # своя нагрузка
.\run-loadtest.ps1 -Rps 6 -Duration 30 -Out demo_mm1.csv    # своё имя файла
.\run-loadtest.ps1 -Mix "light=70,medium=20,heavy=10"       # свой микс
```

## Что смотреть в Grafana

Дашборд «Coursework Observability» содержит панели:

- **Gateway Latency Avg / P95 / P99** — гистограммы задержек на gateway
- **Backend Active Requests** — текущее число активных запросов на каждом backend
- **Estimated λ / μ / ρ per backend** — те самые M/M/1 параметры, оценённые в реальном времени
- **Estimated W per backend** — ожидаемое время в системе (главная метрика для выбора)
- **Selection Distribution** — какую долю трафика отправили на каждый backend

## Структура экспериментов

Готовые результаты лежат в `result_loadgen/slides/`:

```
result_loadgen/slides/
├── basic/        — базовый сценарий (rps=4, rps=6) для трёх режимов
│   ├── summary_rr_basic_4.json
│   ├── summary_mm1_basic_4.json
│   ├── summary_mm1plus_basic_4.json
│   └── ...
└── stress/       — стресс-тест (ступенчатая нагрузка)
    ├── summary_rr_stress.json
    └── ...
```

Логи запусков gateway/backend хранятся в `runlogs/` — там `*.out.log` (stdout) и
`*.err.log` (stderr) для каждого режима.

## Эндпоинты

| Сервис    | Адрес                                       | Что отдаёт                          |
|-----------|---------------------------------------------|-------------------------------------|
| gateway   | `GET http://localhost:8090/work?kind=light` | проксирует запрос на выбранный backend |
| gateway   | `GET http://localhost:8090/stats`            | JSON со всеми метриками: λ, μ, ρ, W, score, ... |
| gateway   | `GET http://localhost:8090/metrics`          | Prometheus exposition format        |
| backend   | `GET http://localhost:8081/work?kind=heavy`  | имитирует обработку запроса         |
| backend   | `GET http://localhost:8081/stats`            | свои локальные метрики              |
| backend   | `GET http://localhost:8081/metrics`          | Prometheus exposition format        |

Пример запроса к `/stats`:

```powershell
curl http://localhost:8090/stats | ConvertFrom-Json | ConvertTo-Json -Depth 5
```

## Типы запросов

В системе есть три типа запросов, у каждого свой "вес" в формуле задержки backend.
Loadgen генерирует их в соответствии с миксом (флаг `-mix`):

| Тип    | Описание                                | По умолчанию доля |
|--------|-----------------------------------------|-------------------|
| light  | Лёгкие запросы (минимальное время)     | 50%               |
| medium | Средние                                 | 30%               |
| heavy  | Тяжёлые (вес ×2-2.5 от light)          | 20%               |

Микс задаётся как `-mix "light=70,medium=20,heavy=10"`. Числа — это весовые
коэффициенты, не проценты (сумма нормируется автоматически).

## Что в коде где

```
gateway/
├── main.go      — bootstrap, флаги, регистрация Prometheus метрик
├── model.go     — типы (Backend, BackendState, evaluation), оценка снапшота
├── routing.go   — handleWork, selectBackend (rr / mm1 / mm1plus)
└── stats.go     — /stats endpoint, обновление Prometheus gauges

backend/
└── main.go      — HTTP-сервер с имитацией работы, профилями, деградацией

loadgen/
├── main.go      — цикл генерации, запись CSV
├── mix.go       — парсинг и weighted-pick миксов
└── summary.go   — агрегирование результатов в JSON
```

## Что НЕ реализовано (это сознательное упрощение)

- Аналитическое решение нелинейного ОДУ dN/dt = λ − μ₀/(1+kN) — в теоретической
  части показано, в коде не интегрируется численно. Деградация реализована напрямую
  в backend через множитель `(1 + k × activeRequests)`.
- DDE (учёт запаздывания) — в теории описано, в коде эффект запаздывания возникает
  естественно из-за окна агрегации метрик 5 секунд (`estimationWindow` в `model.go`).
- Анализ устойчивости и поиск критических состояний — теоретическая часть, в коде
  отображается косвенно: gateway помечает backend как `stable: false` при ρ ≥ 1.

## Известные ограничения

- На Linux Prometheus не дотягивается до хоста без `extra_hosts: host-gateway`
  (в `docker-compose.yml` это уже прописано).
- Loadgen хранит все результаты в памяти — при rps × duration > 10⁶ это съест
  оперативку. Для типичных прогонов курсовой (rps ≤ 50, duration ≤ 60s) это не проблема.
- Метрики обновляются только при выборе backend (gateway-side) и при ответе
  (backend-side). Если 5 секунд нет трафика — оценки λ занулятся.

## Лицензия

Учебный проект. Можно использовать как образец, но это не production-ready
балансировщик — это исследовательский стенд для курсовой по теории массового обслуживания.
