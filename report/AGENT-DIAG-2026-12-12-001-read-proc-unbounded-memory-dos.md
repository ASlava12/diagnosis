# Уязвимость: неограниченное потребление памяти при `read_proc` / `read_sys` (DoS → падение сервиса)

- **ID отчёта:** AGENT-DIAG-2026-12-12-001
- **Класс:** CWE-400 (Uncontrolled Resource Consumption) → CWE-770 (Allocation of Resources Without Limits or Throttling)
- **CVSS v3.1 (предварительно):** 6.5 (AV:N/AC:L/PR:L/UI:N/S:U/C:N/I:N/A:H) — аутентифицированный ключом клиент способен уронить весь сервис.
- **Статус:** подтверждено локальным PoC + живым падением на `192.168.1.72` (production host).

## Краткое описание

Инструменты `read_proc` и `read_sys` получают на вход абсолютный путь (`args["path"]`). Он проходит валидацию `SafeFS` (`/proc`, `/sys`, `/etc`), но чтение файла выполняется так, что ограничение на размер (`MaxOutputBytes`/`DIAG_MAX_OUTPUT_BYTES`) применяется **после** того, как весь файл уже прочитан в память. Достаточно одного вызова `read_proc` с путём `/proc/kcore` (размер по `stat` — 128 TiB на реальном Linux-хосте), чтобы Go-runtime попробовал аллоцировать весь размер файла одним блоком и убил процесс (`runtime: out of memory`).

## Уязвимый код

`internal/diag/service.go`, функция `ReadFileArg`:

```go
func (s *Service) ReadFileArg(ctx context.Context, base string, args map[string]any) (any, error) {
	p := getString(args, "path")
	if p == "" {
		return nil, errors.New("path is required")
	}
	path, err := safeJoin(base, p)
	if err != nil {
		return nil, err
	}
	data, err := s.FS.ReadFile(path)      // ← читает ВЕСЬ файл в память
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > s.Limits.MaxOutputBytes {
		data = data[:s.Limits.MaxOutputBytes] // ← ограничение применяется ПОСЛЕ чтения
	}
	...
}
```

`internal/diag/fs.go`, функции `SafeFS.ReadFile` и `SafeFS.ReadFileLimited`:

```go
func (s *SafeFS) ReadFile(p string) ([]byte, error) {
	...
	info, err := os.Stat(resolved)
	...
	if info.IsDir() {
		return nil, fmt.Errorf("%q is a directory", clean)
	}
	return os.ReadFile(resolved)   // ← игнорирует info.Size(); аллоцирует по фактическому stat.size
}

func (s *SafeFS) ReadFileLimited(p string, max int64) ([]byte, error) {
	b, err := s.ReadFile(p)         // ← полный файл в памяти
	if err != nil { return nil, err }
	if max > 0 && int64(len(b)) > max {
		return b[:max], nil          // ← ограничение ПОСЛЕ полного чтения
	}
	return b, nil
}
```

Функция `os.ReadFile` в stdlib Go вызывает `f.Stat()` и аллоцирует `make([]byte, 0, stat.Size())` одним куском. Для `/proc/kcore` `stat.Size()` = 128 TiB → аллоцируется 128 TiB.

Доступность атаки: `read_proc` и `read_sys` — публичные MCP-tools, путь к `/proc/kcore` попадает в allowlist (`/proc`). Никаких отдельных флагов или скоупов нет — любой клиент с валидным API-ключом может это вызвать.

## Доказательства

### A. Локальный детерминированный PoC

Файл: `report/poc/unbounded_read_test.go`.

Запуск:
```bash
cd /Users/vart/Projects/beget_me/agent_diagnostic
go test ./report/poc -run TestReadFileLimitedIgnoresCapForSparseFile -v
```

Вывод (фрагмент):
```
=== RUN   TestReadFileLimitedIgnoresCapForSparseFile
    unbounded_read_test.go:55: returned bytes          = 16 (cap was 16)
    unbounded_read_test.go:56: declared on-disk size   = 512 MiB (sparse; only 1 byte really exists)
    unbounded_read_test.go:57: process allocated       = 512 MiB during ReadFileLimited
    unbounded_read_test.go:64: CONFIRMED: 16-byte cap did NOT bound memory; whole 512 MiB file was read
--- PASS
```

Механизм доказан на реальном пакете: аллокация равна размеру файла, а не заданному ограничению.

### B. Живой production-триггер

На `192.168.1.72`:
```bash
ssh root@192.168.1.72 'stat -c "%s" /proc/kcore'
# 140737471598592   (~128 TiB)
```

Сервер запущен с стандартными лимитами:
```bash
DIAG_MAX_OUTPUT_BYTES=2097152   # 2 MiB
```

МCP-вызов:
```json
{
  "jsonrpc":"2.0","id":2,"method":"tools/call",
  "params":{"name":"read_proc","arguments":{"path":"kcore"}}
}
```

Результат (снимок с живого хоста):
```
response (first 250 bytes):           ← пустой ответ
server RSS before=10608 after=GONE kB ← процесс умер
SERVER DIED during read_proc(path=kcore)
```

В логе сервера:
```
runtime: out of memory: cannot allocate 140737475772416-byte block (7798784 in use)
goroutine ... mcp.(*stream).keepAlive ... streamable.go:1145
```

Требовался один блок на **140,737,475,772,416 байт** (~128 TiB) при текущем использовании 7.8 MiB — аллокация невозможна, runtime роняет процесс (не recoverable — это fatal error в Go).

## Влияние

- **Аутентифицированный DoS.** Любой клиент, которому выдан API-ключ (а ключ нужен и по дизайну), одним вызовом `read_proc`/`read_sys` роняет весь сервис. Все активные сессии, все ожидающие запросы, все SSE-стримы — обрываются.
- **Обход всех имеющихся лимитов.** `DIAG_MAX_OUTPUT_BYTES` настраивается, но бесполезен: лимит проверяется уже после того, как память съедена. `DIAG_REQUEST_TIMEOUT` тоже не спасает — аллокация в Go fatal и не прерывается контекстом (`os.ReadFile` не принимает `ctx`).
- **Усиливается на systemd-развёртывании:** если `Restart=on-failure`, сервис перезапустится; но атакующий сможет ронять его в цикле (дешёвый crash-loop DoS). При `Restart=always` и `StartLimitBurst` — сервис будет помечен failed и перестанет рестартовать.
- **Не только `kcore`.** Тот же путь применим к `/proc/kpagecount`, `/proc/kpageflags` (размер зависит от RAM, обычно десятки GiB) и к `/sys/firmware/efi/...` на крупных машинах. `kcore` — самый эффективный триггер.

## Почему существующие меры не помогли

- `SafeFS` проверяет путь, но не размер.
- `limitedBuffer` ограничивает вывод внешних команд, но `read_proc`/`read_sys` внешнюю команду не запускают.
- `concurrencyLimit`, `requestDeadline`, `PropagateRequestCancellation` защищают сетевой слой, но не спасают от fatal-error внутри `os.ReadFile`, которая не прерывается контекстом.
- `DIAG_MAX_OUTPUT_BYTES` применяется *пост-фактум*.

## Предлагаемое исправление

В `SafeFS.ReadFile`/`ReadFileLimited` читать **ограниченно**, а не пост-фактум. Например:

```go
func (s *SafeFS) ReadFileLimited(p string, max int64) ([]byte, error) {
	clean, err := cleanPath(p)
	if err != nil { return nil, err }
	if !s.allowed(clean) { return nil, ... }
	resolved, err := filepath.EvalSymlinks(clean)
	if err != nil { return nil, err }
	if !s.allowed(resolved) { return nil, ... }

	f, err := os.Open(resolved)
	if err != nil { return nil, err }
	defer f.Close()
	info, err := f.Stat()
	if err != nil { return nil, err }
	if info.IsDir() { return nil, fmt.Errorf("%q is a directory", clean) }

	if max <= 0 { max = 1 << 20 }        // безопасный дефолт
	buf := make([]byte, 0, min64(max, 128<<10)) // старт small
	// Читаем max+1 байт: если удалось прочитать больше max — файл больше лимита.
	buf = buf[:cap(buf)]
	n, err := io.ReadAtLeast(f, buf, len(buf))
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF { return nil, err }
	buf = buf[:n]
	if int64(len(buf)) > max {
		return nil, fmt.Errorf("file %q exceeds read limit %d bytes", clean, max)
	}
	return buf, nil
}
```

Либо через `io.CopyN` с динамическим буфером — важно, чтобы **аллоцированное и прочитанное** было ограничено `max`.

Также стоит:
1. Добавить в `ReadFileArg` параметр `max_bytes` на уровне MCP-tool и передавать его в `ReadFileLimited`, вместо последующего обрезания.
2. Перед чтением явно сравнивать `info.Size()` с разумным потолком (например, `DIAG_MAX_READ_FILE_BYTES`) и сразу возвращать ошибку "file too large", не открывая сам файл.
3. Для `/proc/kcore` и подобных псевдо-файлов (stat.size огромен, но реальное чтение может остановиться раньше) — использовать явный "hard cap" с явным truncation-flag в ответе (`truncated: true`), а не пытаться прочитать весь заявленный размер.

## Arтефакты

- `report/poc/unbounded_read_test.go` — детерминированный PoC (проходит, фиксирует аллокацию 512 MiB при cap=16).
- `report/poc/README.md` — как запустить.
- Снимки живого падения — в разделе «Доказательства / B» выше (лог `/tmp/kcore.log` на `192.168.1.72`).

## Хронология

- **2026-12-12:** найдено в ходе code review `SafeFS.ReadFile` / `ReadFileArg`; подтверждено локальным PoC (`go test ./report/poc`) и живым вызовом `read_proc path="kcore"` на production-хосте → `runtime: out of memory: cannot allocate 140737475772416-byte block (7798784 in use)`, сервер упил.

---

## Статус: ИСПРАВЛЕНО (2026-12-12)

Фикс применён в `internal/diag/fs.go`: `os.ReadFile` заменён на ограниченное
чтение через `io.LimitReader` (`readBounded`); лимит `DIAG_MAX_OUTPUT_BYTES` теперь
применяется ВО ВРЕМЯ чтения, а не пост-фактум. `SafeFS.ReadFile` дополнительно
имеет дефолтный потолок 8 MiB.

Живое доказательство (`192.168.1.72`, бинарь SHA-256
`03f99a03bcf2137286c846244ee24a27d3e4d27cc1893b79efd329628afe3cdb`):
`read_proc {"path":"kcore"}` при `DIAG_MAX_OUTPUT_BYTES=4096` →
`bytes=4096 truncated=true`, процесс АКТИВЕН (без `out of memory`).
Регресс-тест: `report/poc/unbounded_read_test.go` (PASS).
