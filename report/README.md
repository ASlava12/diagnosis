# Архив аудита diagnosis

Отчёты описывают предыдущую версию. В 0.2 универсальные операции чтения удалены, чтение ограничено по объёму, а каждый источник открывается через отдельный `os.Root`. Для долгих соединений выделен отдельный лимит.

- [AGENT-DIAG-2026-12-12-001-read-proc-unbounded-memory-dos](AGENT-DIAG-2026-12-12-001-read-proc-unbounded-memory-dos.md)
- [AGENT-DIAG-2026-12-12-002-read-proc-symlink-scope-escape](AGENT-DIAG-2026-12-12-002-read-proc-symlink-scope-escape.md)
- [AGENT-DIAG-2026-12-12-003-sse-stream-pins-concurrency-slot](AGENT-DIAG-2026-12-12-003-sse-stream-pins-concurrency-slot.md)

Проверки выполняются командой `go test ./report/poc ./cmd/agent-diagnostic`.
