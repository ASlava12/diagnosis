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

## Example: collect SMART for all NVMe disks

```json
{
  "version": 1,
  "steps": [
    {"id": "disks", "call": "list_disks", "args": {}},
    {"id": "nvmes", "op": "filter", "source": "#disks.disks", "where": {"name": {"op": "contains", "value": "nvme"}}},
    {
      "id": "smart",
      "op": "foreach",
      "source": "#nvmes",
      "max": 20,
      "steps": [
        {"id": "one", "call": "get_disk_smart", "args": {"device": "item.dev_path"}}
      ],
      "output": "#one"
    }
  ],
  "output": "#smart"
}
```

## Safety properties

- Only registered diagnostic tool names can be called.
- Commands run without a shell; device and mount arguments are validated.
- File access is restricted to configured roots such as `/proc` and `/sys`.
- Step count, iteration count and output size are capped.
- The DSL is declarative: no user-defined functions, imports, filesystem writes or networking.
