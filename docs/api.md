# Diagnosis MCP API v1

The application version comes from MCP initialization and `get_agent_status`. Negotiate the MCP protocol separately. The [client example](../examples/clients/check.py) exercises Streamable HTTP. Use a single credential throughout a session and reconnect after a successful key reload.

## Discovery

Use MCP `tools/list` as the current catalog for this session. Every published tool has the read-only annotation. No operation accepts an executable or a shell command. An annotation is a client hint. The server independently restricts dispatch and system calls.

The minimum Full catalog includes `get_agent_status`, `get_capabilities`, `get_health_summary`, `diagnose_host`, `get_system_info`, `get_cpu_info`, `get_load`, `get_memory`, `get_uptime`, `get_disk_usage`, `get_disk_inodes`, `list_disks`, `list_filesystems`, `get_temperatures`, `get_interfaces`, `get_network_summary`, `get_sysctl`, `list_processes`, `list_tools` and `code_mode`. A tool can report unavailable data when its source is inaccessible.

Compact exposes `get_health_summary`, `discover_metrics`, `get_metrics` and `code_mode`. Both modes add `get_metrics_history` when history is enabled. Discover Compact metrics via `discover_metrics` and pass the exact name and optional argument object to `get_metrics`. See [scenarios and units](diagnostics.md). Credential scope controls container access in either mode.

The set of optional metrics can change within a session. Refresh on list changes and before retrying an unavailable metric. A stale snapshot, utility mismatch or missing permission can remove a metric from every dispatcher.

## Inputs and outputs

Send one JSON argument object with unique field names. Omit unused properties. Unknown top-level arguments and invalid types fail validation. For example, send a numeric limit rather than a quoted number. Nested metric calls use the same schema as direct calls. For [Code Mode](code_mode.md), use either inline steps or a single `program` property.

Use `structuredContent` for successful results. The text content contains the same JSON. Handle both protocol errors and tool results with `isError`. Error text is for operators and may change. Do not retry invalid arguments. On an output limit error narrow the query or lower the requested number of rows.

| Call | Stable result fields |
| --- | --- |
| `get_health_summary` with no arguments | `status`, `checks` object and `issues` array |
| `diagnose_host` | `scenario`, `status`, `issue_count` before truncation and `issues` array |
| `get_agent_status` | `version`, `mode`, `goroutines`, `sandbox` and `collectors` |
| `discover_metrics` | `metrics` array of names |
| `get_metrics_history` | `interval_seconds`, `count` and `samples` in chronological order |

Overall health can be `ok`, `partial`, `warning`, `critical` or `unknown`. Partial means at least one check succeeded and others were unknown, with no warning or critical finding. Check `unknown_checks` when present. Summary and problem-only views omit detailed checks. Respect `truncated` and treat absent observations as unknown.

Within v1, clients should ignore new result fields and tolerate newly discovered metrics. Removing a documented core call, changing its meaning or making an optional argument required calls for a major version change. Availability, visibility and hard limits can change as isolation requirements evolve.
