# Уязвимость 002: `read_proc` не ограничен `/proc` — выход в соседний корень через symlink и утечка секретов

- **ID отчёта:** AGENT-DIAG-2026-12-12-002
- **Класс:** CWE-59 (Improper Link Resolution Before File Access) + CWE-200 (Exposure of Sensitive Information) + CWE-668 (Exposure of Resource to Wrong Sphere)
- **CVSS v3.1 (предварительно):** 6.5 (AV:N/AC:L/PR:L/UI:N/S:U/C:H/I:N/A:N) — аутентифицированный ключом клиент читает файлы за пределами декларируемой области инструмента и раскрывает секреты.
- **Статус:** подтверждено живым вызовом на `192.168.1.72` (реальная утечка `/etc/shadow`) + переносимым детерминированным PoC.

## Краткое описание

Инструмент `read_proc` по названию и по смыслу читает `/proc`. Он принимает аргумент `path`, который склеивается с базой `/proc` функцией `safeJoin`. Однако в `/proc` живут magic-symlink'и `/proc/<pid>/root` (chroot-корень процесса, у PID 1 это `/`). После `filepath.EvalSymlinks` путь `1/root/etc/shadow` разрешается в `/etc/shadow`, а финальная проверка `SafeFS.allowed(resolved)` сравнивает разрешённый путь с **общим списком всех корней** `[/proc, /sys, /etc]`. `/etc/shadow` попадает под `/etc` → проверка проходит → сервер (работающий под root) читает и возвращает хэши паролей.

То есть «proc-инструмент» фактически читает любой из трёх корней, включая `/etc`, и через symlink-трюк обходит даже то, что лежало бы за `/proc`. `read_sys` уязвим аналогично.

## Уязвимый код

`internal/diag/fs.go`:

```go
func (s *SafeFS) ReadFile(p string) ([]byte, error) {
	clean, err := cleanPath(p)
	...
	if !s.allowed(clean) {                 // lexical: /proc/1/root/... → под /proc → OK
		return nil, fmt.Errorf("%w: %s", ErrPathNotAllowed, clean)
	}
	resolved, err := filepath.EvalSymlinks(clean) // → /etc/shadow
	...
	if !s.allowed(resolved) {               // /etc/shadow под корнем /etc → OK (НО это другой корень!)
		return nil, fmt.Errorf("%w: symlink %s -> %s", ErrPathNotAllowed, clean, resolved)
	}
	...
	return os.ReadFile(resolved)
}
```

Корень проблемы: `allowed()` проверяет «принадлежность к любому из корней», а не «инструмент → конкретный корень». У `read_proc` база `/proc`, но разрешённый symlink-таргет может лечь в `/etc` или `/sys`, и это принимается.

Дополнительно: `read_proc` вообще не принимает и не проверяет ожидаемый префикс `/proc` после разрешения symlink'а.

## Живое доказательство (production `192.168.1.72`, сервер под root)

Вызовы MCP-инструмента `read_proc`:

| path | bytes | что вернулось |
|---|---|---|
| `1/cmdline` | 51 | `/usr/lib/systemd/systemd\x00--system...` (норм, диагностично) |
| `1/environ` | 31 | `TERM=linux...` (у systemd пусто, но на других pid это секреты) |
| `kallsyms` | 4096 | `ffffffffac400000 T _text ...` → **раскрытие KASLR** |
| `1/root/etc/shadow` | 1112 | **`root:$y$j9T$1XccQIrHo5JqDf0mKxVrH/$a9r8...:20782:...`** → хэши паролей |
| `1/root/etc/passwd` | 1780 | список пользователей |

Ключевой факт: вызов, который клиент ожидает как «чтение /proc», вернул содержимое `/etc/shadow` (файл `0640 root:shadow`), потому что сервер работает с правами root, а symlink-разрешение вывело нас в корень `/etc`.

## Локальный переносимый PoC

Файл: `report/poc/proc_scope_symlink_test.go` (работает на macOS/Linux, эмулирует `/proc/1/root` через temp-dir symlink, не требует реального `/proc`).

Запуск:
```bash
cd /Users/vart/Projects/beget_me/agent_diagnostic
go test ./report/poc -run TestReadProcEscapesIntoEtcViaSymlink -v
```

Вывод (фрагмент):
```
requested path     = .../proc/1/root/etc/shadow
after EvalSymlinks = .../etc/shadow
returned content   = root:$y$j9T$SALT$HASH:20782:0:99999:7:::
CONFIRMED: a proc-scoped path escaped into a sibling /etc root and leaked the shadow hash
```

## Влияние

- **Утечка секретов.** Любым держателем API-ключа читаются `/etc/shadow` (хэши паролей — оффлайн-брутфорс), `/etc/passwd`, любой файл из `/etc` (в т.ч. конфиги с токенами/ключами в `0640/0600`, доступные root-процессу), а через `/proc/<pid>/environ` — переменные окружения процессов (часто содержат секреты).
- **Раскрытие KASLR** через `read_proc path=kallsyms` (адреса `ffffffffac400000 T _text` и т.п.). Это понижает защиту от эксплуатации других kernel-багов.
- **Обход «декларируемой области».** Инструмент называется `read_proc`, но по факту это «read any of /proc,/sys,/etc (+ symlink-escape)». Клиент/оркестратор не может полагаться на ограничение области по имени инструмента.
- **Доступно из коробки**, без спец-флагов; не мешает read-only (всё через `os.ReadFile`, без записи).

## Почему прошлые меры не закрыли

- `SafeFS.allowed` проверяет принадлежность к множеству корней, а не «корень инструмента». Проверка symlink'а есть, но она осознанно разрешает любой из корней, поэтому escape в соседний корень не считается нарушением.
- `MaxOutputBytes` ограничивает размер дампа, но не секретность содержимого.

## Предлагаемое исправление

1. Привязать инструмент к ОДНОМУ корню и проверять разрешённый путь именно против него:
```go
// в ReadFileArg/ListDirArg передавать единственный разрешённый корень base
// и в SafeFS сравнивать resolved с ЭТИМ корнем, а не со всем списком Roots.
```
   Напр., `SafeFS.ReadFileUnder(base, p)`, где финальный `EvalSymlinks`-результат обязан остаться под `base` (строгий `rel` без `..` и без выхода из `base`).
2. Отдельно решить, нужен ли `/etc` вообще как generic-корень. `get_dns` читает `/etc/resolv.conf`/`/etc/hostname` точечно — для этого `/etc` в глобальном allowlist read_proc/read_sys не обязателен.
3. Блокировать/канонизировать traversal через `/proc/<pid>/root`, `/proc/<pid>/cwd`, `/proc/<pid>/exe`, `/proc/<pid>/fd/*` (это symlink'и-ловушки), либо явно запрещать paths, содержащие сегмент `/root/`, `/cwd/`, `/fd/`, `/exe/` после pid.
4. Для `kallsyms`/`kcore` — держать policy «read-only diag files» явно (allowlist имён `/proc/*`), а не «всё под /proc». То же защищает и от DoS из 001 (kcore).

## Связь с 001

Это соседний, но независимый баг того же модуля `fs.go`: 001 — про объём памяти при чтении; 002 — про область доступа и symlink-escape. Оба устраняются общим переходом к строгим, привязанным к корню, ограниченным-bytes/имени читалкам.

## Артефакты

- `report/poc/proc_scope_symlink_test.go` — переносимый PoC (PASS).
- `report/poc/README.md` — запуск.
- Таблица живых вызовов (выше) — реальный лог `192.168.1.72`.

## Хронология

- **2026-12-12:** выявлено при review `fs.go` + `service.go`; подтверждено живым `read_proc path="1/root/etc/shadow"` (хэши) и `path="kallsyms"` (KASLR) на `192.168.1.72`; изолировано в переносимом Go-PoC с temp-dir symlink.

---

## Статус: ИСПРАВЛЕНО (2026-12-12)

Фикс применён в `internal/diag/fs.go` + `internal/diag/service.go`: добавлены
`underBase`, `ReadFileUnderCapped`, `ReadDirUnder`; `read_proc`/`read_sys`/
`list_proc`/`list_sys` теперь проверяют, что результат `EvalSymlinks` остаётся
внутри СВОЕГО корня инструмента, а не общего списка `[/proc, /sys, /etc]`.

Живое доказательство: `read_proc {"path":"1/root/etc/shadow"}` →
`isError=true` (`"/etc/shadow" escapes "/proc"`); легитимный
`read_proc {"path":"1/cmdline"}` по-прежнему возвращает 51 байт. Тот же бинарь
SHA-256 `03f99a0…`. PoC-класс зафиксирован в `report/poc/proc_scope_symlink_test.go`.
