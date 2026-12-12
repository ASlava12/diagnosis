# Уязвимость 003: долгий GET-стрим (SSE) удерживает слот `concurrencyLimit` — истощение пула при `transport=both`/`sse`

- **ID отчёта:** AGENT-DIAG-2026-12-12-003
- **Класс:** CWE-400 (Uncontrolled Resource Consumption) / CWE-770 (Allocation of Resources Without Limits or Throttling) — доступность
- **CVSS v3.1 (предварительно):** 5.3 (AV:N/AC:L/PR:L/UI:N/S:U/C:N/I:N/A:L) — требуется валидный API-ключ и включённый SSE-транспорт (`DIAG_TRANSPORT=both` или `sse`), иначе дефолтный `streamable` не затронут.
- **Статус:** подтверждено детерминированным unit-PoC против реальных `concurrencyLimit`/`requestDeadline` и живым прогоном на `192.168.1.72` (бинарь `281be85…`, сервер под root, `transport=both`, `MAX_CONCURRENT=1`).

## Краткое описание

`concurrencyLimit` в `cmd/agent-diagnostic/main.go` (176–187) не фильтрует по HTTP-методу и держит слот пула фиксированного размера (`DIAG_MAX_CONCURRENT_REQUESTS`, дефолт 64) **всю длительность `ServeHTTP`**. При этом `requestDeadline` (157–174) навешивает `context.WithTimeout` только на `POST`/`DELETE`, а у `http.Server` стоит `WriteTimeout: 0` и `IdleTimeout: 120s` — то есть долгоживущие GET-стримы намеренно не прерываются на уровне транспорта. `SSEOptions` (`protectedHandler`, 148–152) вообще не получает `SessionTimeout`/`StreamKeepAlive` (в отличие от `StreamableHTTPOptions`, где они есть).

Следствие: **один холостой `GET /sse`** (открыл соединение, получил `event: endpoint`, но не шлёт JSON-RPC) держит единственный слот пула неограниченно долго. При `MAX_CONCURRENT=N` достаточно `N` открытых (или упорно переподключающихся) SSE-клиентов, чтобы все POST-запросы к `/mcp` начали возвращать `429 Too Many Requests` без какой-либо «дорогой» работы.

## Уязвимый код

`cmd/agent-diagnostic/main.go`:

```go
// 76–80: порядок обёрток
var rootHandler http.Handler = protectedHandler(cfg, keys, logger, mcpSrv)
rootHandler = requestDeadline(cfg.RequestTimeout, rootHandler) // timeout только для POST/DELETE
rootHandler = concurrencyLimit(cfg.MaxConcurrentRequests, rootHandler) // слот на весь ServeHTTP
rootHandler = hostChecker(cfg.AllowedHosts, rootHandler)
mux.Handle("/", loggingMiddleware(logger, rootHandler))

// 86–88
ReadTimeout: 15 * time.Second,
WriteTimeout: 0,          // стримы намеренно не режутся
IdleTimeout: 120 * time.Second,

// 136–143: у streamable есть таймаут сессии + keep-alive
opts := &mcp.StreamableHTTPOptions{
	SessionTimeout:               cfg.SessionTimeout,
	PropagateRequestCancellation: true,
	StreamKeepAlive:              30 * time.Second,
	…
}

// 148–151: у SSE — НИЧЕГО из этого
opts := &mcp.SSEOptions{
	DisableLocalhostProtection: cfg.DisableLocalhostProtect,
	MaxRequestBodyBytes:        cfg.MaxRequestBodyBytes,
}
inner.Handle(cfg.SSEPath, mcp.NewSSEHandler(func(*http.Request) *mcp.Server { return mcpSrv }, opts))

// 157–174: deadline только на POST/DELETE
func requestDeadline(timeout time.Duration, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost || r.Method == http.MethodDelete {
			ctx, cancel := context.WithTimeout(r.Context(), timeout)
			defer cancel()
			…
		}
		next.ServeHTTP(w, r) // GET — вообще без дедлайна
	})
}

// 176–187
func concurrencyLimit(maxInFlight int, next http.Handler) http.Handler {
	sem := make(chan struct{}, maxInFlight)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case sem <- struct{}{}:
			defer func() { <-sem }()
			next.ServeHTTP(w, r)
		default:
			w.Header().Set("Retry-After", "1")
			http.Error(w, "too many in-flight requests", http.StatusTooManyRequests)
		}
	})
}
```

Важно для честной оценки: `/healthz` и `/readyz` зарегистрированы прямо на `mux` (`mux.HandleFunc("GET /healthz", …)`) и **не проходят** через `concurrencyLimit`. То есть это **не полный** «мёртвый» сервис — `healthz` остаётся 200. Затронуты только MCP-эндпоинты, то есть фактическая недоступность сервиса для всех клиентов, которые хотят работать, при малом числе бездельничающих стримов от одного клиента.

## Локальный детерминированный PoC

Файл: `cmd/agent-diagnostic/concurrency_sse_test.go` (вызывает реальные функции `concurrencyLimit`/`requestDeadline` из `package main`, без сети и без `/proc`).

Запуск:
```bash
cd /Users/vart/Projects/beget_me/agent_diagnostic
go test ./cmd/agent-diagnostic -run 'Concurrency|Deadline' -v
```

Вывод:
```
=== RUN   TestConcurrencyLimitHoldsSlotForLongLivedGET
--- PASS: TestConcurrencyLimitHoldsSlotForLongLivedGET (0.03s)
=== RUN   TestRequestDeadlineSkipsGET
--- PASS: TestRequestDeadlineSkipsGET (0.20s)
PASS
ok  	github.com/ASlava12/diagnosis/cmd/agent-diagnostic	0.456s
```

Что доказывает каждый тест:
- `TestConcurrencyLimitHoldsSlotForLongLivedGET`: пул = 1; один «никогда не возвращающийся» GET занял слот → следующий `POST /mcp` получил `429`; после освобождения GET-а `POST` перестал быть `429`. Механизм изолирован от SDK и сети.
- `TestRequestDeadlineSkipsGET`: обработчик спит 200 мс, дедлайн — 50 мс, но `GET` доживает до конца (дедлайн его не прервал), тогда как `POST` под тем же дедлайном был бы урезан. То есть `requestDeadline` **обходит GET** — это и есть причина, по которой долгий стрим держит слот бесконечно.

## Живое доказательство (production `192.168.1.72`, `transport=both`, `MAX_CONCURRENT=1`, `RequestTimeout=30s`)

```
=== open one idle GET /sse (never issues JSON-RPC traffic) ===
event: endpoint
data: /sse?sessionid=5PEF6ZLTFD47KT66TXKO43YJY3

=== POST /mcp initialize while SSE holds the only slot ===
first POST status=429 (429 = slot pinned by idle GET /sse)
too many in-flight requests

=== release the SSE stream ===
=== POST /mcp initialize again after release ===
second POST status=200 session=ZWIK4RZCSAJ2DPAAYM2XX2Y24Z (200 = slot released)

=== health still reachable (registered on mux, not under rootHandler) ===
{"status":"ok","read_only":true}

=== server log ===
msg=http method=POST path=/mcp status=429 duration_ms=0 key="" query_len=0
```

Иначе говоря: **один** холостой `GET /sse` (без единого JSON-RPC-сообщения) полностью закрыл `/mcp` для `POST`. После `kill` этого клиента всё немедленно вернулось в норму. Логи подтверждают `429` именно на `POST /mcp`. `healthz` остался 200.

## Влияние

- **Голодание доступности MCP при `transport=both`/`sse`.** При `DIAG_MAX_CONCURRENT_REQUESTS=64` атакующему (или просто нерадивому SDK-клиенту) достаточно держать ~64 открытых SSE-соединения, чтобы все POST `/mcp` вернули `429`. Дешевле не бывает: JSON-RPC-трафик не нужен, состояние сервера почти не расходуется, CPU ~0.
- **Усугубляется отсутствием лимита по клиенту/IP:** `concurrencyLimit` — глобальная семафора, одного клиента достаточно, чтобы забить пул целиком. Отдельного `per-IP`/`per-key` квоты нет.
- **Взаимодействует с другими находками:** при `transport=streamable` (дефолт) риск меньше, потому что там есть `SessionTimeout` и `StreamKeepAlive`, но сам `GET /mcp` (streamable «открытый» стрим) тоже не попадает под `requestDeadline`. Т.е. дефект шире, чем только SSE: это общая асимметрия `concurrencyLimit` vs `requestDeadline` на GET.
- **Обход уже настроенных лимитов:** `DIAG_REQUEST_TIMEOUT` не спасает, потому что по построению на GET не навешивается.

## Почему прошлые меры не закрыли

- `PropagateRequestCancellation: true` стоит **только** в `StreamableHTTPOptions`, а не в `SSEOptions`; при этом в SSE он и не нужен как лекарство от холостых GET — проблема в том, что никто из SDK'шных опций SSE не ограничивает время жизни соединения.
- `concurrencyLimit` сам по себе правильный (защита от переразгона), но в паре с GET-исключением из `requestDeadline` превращается в рычаг: держим слот → отказ всем остальным.

## Предлагаемое исправление

Один из вариантов (или комбинация):

1. **Явный лимит для долгих GET** — держать две отдельные семафоры:
   - `MaxConcurrentShort` (для POST/DELETE с дедлайном) и
   - `MaxConcurrentStreams` (для GET/SSE/открытых стримов), со своим таймаутом.
   Тогда «дорогой POST» не блокируется бездельничающим GET.
2. **Навесить дедлайн и на GET-стримы** (или хотя бы на SSE):
   - добавить `DIAG_STREAM_TIMEOUT` (напр. 5 мин) и применять его в `requestDeadline` для всех методов, кроме тех, где `Accept` явно длинный (стрим SSE), но с явным ограничением максимального времени жизни стрима.
3. **Пер-ключ / пер-IP квоты:** отдельно ограничить число одновременных открытых GET/стримов на `FingerprintFromContext(r.Context())`. Сейчас `loggingMiddleware` уже извлекает `key`/`client`, но `concurrencyLimit` его не видит — легко добавить per-key counter с `sync.Mutex` поверх существующей `sem`.
4. **Перенести `SessionTimeout`/`StreamKeepAlive` и в `SSEOptions`** — посмотреть, есть ли у SDK соответствующие поля (на момент ревью `SSEOptions` их не принимает, но стоит регулярно пересматривать API SDK).
5. **Документировать компромисс:** в README явно указать, что при `transport=both` нужно поднять `DIAG_MAX_CONCURRENT_REQUESTS` или включить `streamable`, если ожидается много долгоживущих SSE-клиентов.

## Связь с 001/002

Это третья, транспортная уязвимость, независимо от `fs.go`:
- 001: память при чтении файлов.
- 002: область доступа файлов + symlink.
- 003: распределение сетевых слотов по HTTP-методам.

Все три — один общий паттерн: **пост-фактум проверка вместо упреждающего лимита**. В 001 лимит применялся после полного чтения; в 003 слот пула захватывается без учёта длительности метода, а дедлайн навешивается только на POST/DELETE.

## Артефакты

- `cmd/agent-diagnostic/concurrency_sse_test.go` — детерминированный unit-PoC против реальных функций `package main` (PASS).
- Секция «Живое доказательство» выше — реальный лог `192.168.1.72` (`/tmp/sse.log`, `/tmp/p1`).

## Хронология

- **2026-12-12:** выявлено при code review `main.go`; подтверждено unit-PoC и живым прогоном (`transport=both`, `MAX_CONCURRENT=1`, `POST /mcp → 429` при одном холостом `GET /sse`).
---

## Статус: ИСПРАВЛЕНО (2026-12-12)

Фикс применён в `cmd/agent-diagnostic/main.go`: `concurrencyLimit` разделён на
два пула — `requestSlots` (POST/DELETE/PUT) и `streamSlots` (GET/HEAD/OPTIONS,
настраивается `DIAG_MAX_CONCURRENT_STREAMS`, дефолт 64). Долгоживущий стрим больше
не может забить слоты под POST.

Живое доказательство: при `DIAG_MAX_CONCURRENT_REQUESTS=1
DIAG_MAX_CONCURRENT_STREAMS=1` открыт холостой `GET /sse`, а `POST /mcp`
(`get_uptime`) возвращает `200` с телом ответа. Регресс-тесты:
`cmd/agent-diagnostic/concurrency_sse_test.go`
(`TestStreamDoesNotStarveRequestPool`, `TestStreamPoolStillBoundsStreams`, PASS).
