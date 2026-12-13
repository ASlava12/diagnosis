"""Test example authentication and request formats against the Linux binary."""
from hashlib import sha256
import json
import os
from pathlib import Path
import secrets
import subprocess
import sys
import time
import tomllib

sys.path.insert(0, "/examples")
from check import check

url = "http://127.0.0.1:18443/mcp"
cfg = tomllib.loads(Path("/examples/codex.toml").read_text())["mcp_servers"]["diagnosis"]
assert cfg == {"url": url, "bearer_token_env_var": "DIAGNOSIS_TOKEN"}
for client in ["claude", "cursor", "vscode"]:
    cfg = json.loads(Path("/examples", client + ".json").read_text())
    server = cfg["servers" if client == "vscode" else "mcpServers"]["diagnosis"]
    assert server["url"] == url and server.get("type", "http") == "http"
    ref = "${DIAGNOSIS_TOKEN}" if client == "claude" else "${env:DIAGNOSIS_TOKEN}"
    assert server["headers"] == {"Authorization": "Bearer " + ref}

keys = [secrets.token_hex(32) for _ in range(2)]
path = Path("/tmp/keys")
path.write_text("\n".join(scope + "sha256:" + sha256(token.encode()).hexdigest()
                          for scope, token in zip(["", "linux:"], keys)))
for mode in ("full", "compact"):
    for history in ("true", "false"):
        agent = subprocess.Popen(["/agent"], stdout=subprocess.DEVNULL,
                                 env=dict(os.environ, DIAG_MODE=mode, DIAG_ADDR="127.0.0.1:18443",
                                          DIAG_HISTORY=history, DIAGNOSTIC_API_KEYS_FILE=str(path)))
        try:
            time.sleep(1)
            for key in keys:
                n = check(key)
                if mode == "compact":
                    assert n == (5 if history == "true" else 4)
                print(mode, history, n, "tools")
        finally:
            agent.terminate()
            agent.wait(timeout=10)
