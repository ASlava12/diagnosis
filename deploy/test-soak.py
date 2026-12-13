"""Measure the Linux agent in an isolated network namespace. Durations in seconds."""
from concurrent.futures import ThreadPoolExecutor
import hashlib
import json
import os
from pathlib import Path
import secrets
import subprocess
import tempfile
import time
import urllib.request


def exercise(agent, key):
    proc = Path("/proc") / str(agent.pid)
    headers = {"Content-Type": "application/json", "Authorization": "Bearer " + key,
               "Accept": "application/json, text/event-stream"}

    def rpc(method, session=headers, **params):
        body = dict(jsonrpc="2.0", id=1, method=method, params=params)
        req = urllib.request.Request("http://127.0.0.1:8080/mcp", json.dumps(body).encode(), session)
        with urllib.request.urlopen(req, timeout=10) as response:
            if "Mcp-Session-Id" in response.headers:
                session["Mcp-Session-Id"] = response.headers["Mcp-Session-Id"]
            raw = response.read().decode()
        if raw.startswith("event:") or raw.startswith("data:"):
            raw = next(line[5:] for line in raw.splitlines() if line.startswith("data:"))
        result = json.loads(raw)["result"]
        if result.get("isError"):
            raise RuntimeError(method + " failed")
        return result

    def ticks():
        return sum(map(int, (proc / "stat").read_text().split()[13:15]))

    def memory(field="VmRSS"):
        return int((proc / "status").read_text().split(field + ":")[1].split()[0])

    time.sleep(2)
    start, cpu = time.monotonic(), ticks()
    time.sleep(int(os.environ.get("IDLE", "300")))
    used = 100 * (ticks() - cpu) / os.sysconf("SC_CLK_TCK") / (time.monotonic() - start)
    idle = memory()
    print(json.dumps(dict(idle_cpu_pct=used, idle_kib=idle)), flush=True)
    rpc("initialize", protocolVersion="2025-06-18", capabilities={}, clientInfo=dict(name="soak", version="1"))
    names = {t["name"] for t in rpc("tools/list")["tools"]}
    required = {"get_health_summary", "list_processes", "diagnose_host", "get_agent_status"}
    if not required.issubset(names):
        raise RuntimeError("Missing workload metrics")

    def concurrent_client(index):
        session = {k: v for k, v in headers.items() if k != "Mcp-Session-Id"}
        rpc("initialize", session, protocolVersion="2025-06-18", capabilities={},
            clientInfo=dict(name="parallel", version="1"))
        try:
            for _ in range(3):
                rpc("tools/call", session, name="diagnose_host", arguments={"scenario": "high_cpu",
                                                                           "detail": "detailed", "limit": 5})
            return memory()
        finally:
            req = urllib.request.Request("http://127.0.0.1:8080/mcp", headers=session, method="DELETE")
            with urllib.request.urlopen(req, timeout=10):
                pass

    start = time.monotonic()
    duration = int(os.environ.get("DURATION", "86400"))
    peak, cycles = idle, 0
    with ThreadPoolExecutor(max_workers=4) as pool:
        while True:
            # Exercise session creation, concurrent reads and teardown throughout
            # the run, alongside one persistent session.
            peak = max(peak, *pool.map(concurrent_client, range(4)))
            for name in ("get_health_summary", "list_processes", "diagnose_host", "get_agent_status"):
                if name in names:
                    result = rpc("tools/call", name=name, arguments={})
                    peak = max(peak, memory())
            goroutines = result["structuredContent"]["goroutines"]
            fds = len(list((proc / "fd").iterdir()))
            elapsed = int(time.monotonic() - start)
            peak = max(peak, memory("VmHWM"))
            if cycles == 0:
                initial = fds, goroutines
            if cycles % 60 == 0 or elapsed >= duration:
                print(json.dumps(dict(seconds=elapsed, parallel_clients=4, cycles=cycles+1, fds=fds, goroutines=goroutines,
                                      rss_kib=memory(), peak_kib=peak)), flush=True)
            if elapsed >= duration:
                break
            cycles += 1
            time.sleep(min(10, duration - elapsed))
    if used >= 0.1 or idle >= 20480 or peak >= 51200 or fds > initial[0]+4 or goroutines > initial[1]+8:
        raise RuntimeError("Resource budget exceeded")


with tempfile.TemporaryDirectory() as tmp:
    token = secrets.token_hex(32)
    path = Path(tmp) / "keys"
    path.write_text("sha256:" + hashlib.sha256(token.encode()).hexdigest() + "\n")
    process = subprocess.Popen([os.environ.get("SOAK_AGENT", "/agent")], env=dict(os.environ, DIAGNOSTIC_API_KEYS_FILE=str(path),
                                                   DIAG_MODE="full"), stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    try:
        exercise(process, token)
    finally:
        process.terminate()
        process.wait(timeout=15)
