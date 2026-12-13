# Code Mode DSL

This service exposes one high-level MCP tool named `code_mode`. It accepts a small JSON DSL instead of a general programming language.

## Example: top CPU processes

```json
{
  "version": 1,
  "steps": [
    {
      "id": "procs",
      "call": "list_processes",
      "args": {"limit": 20, "sort_by": "cpu_percent", "order": "desc", "sample_ms": 300}
    },
    {"id": "summary", "op": "object", "fields": {"top": "#procs.procs"}}
  ],
  "output": "#summary"
}
```

## Limits

Only registered diagnostics are callable. Recursive `code_mode` calls are rejected. There are no commands, imports, file operations or networking primitives in the DSL.

The default limits are 20 steps per list, 200 iterations, 200 result items and depth 10. A program may lower its limits. All branches and loops share a maximum of 20 diagnostic calls and a 4 MiB accounting budget for arguments and intermediate values. The budget counts referenced subtrees each time and includes a per-value overhead. It is not a measurement of Go heap usage.
