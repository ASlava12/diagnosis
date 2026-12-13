"""Integration checks with a synthetic Docker snapshot in a disposable container."""
from contextlib import ExitStack
from datetime import datetime, timezone
from hashlib import sha256
import json
import os
from pathlib import Path
import secrets
import signal
import subprocess
import time
from urllib.error import HTTPError
from urllib.parse import urljoin
from urllib.request import Request, urlopen

base = "http://127.0.0.1:8080"
keys = [secrets.token_hex(32) for _ in range(2)]
path = Path("/tmp/keys")
path.write_text("\n".join(scope + "sha256:" + sha256(key.encode()).hexdigest()
                          for scope, key in zip(["", "linux:"], keys)))
snapshot = Path("/run/diagnosis-docker/status.json")
snapshot.parent.mkdir(exist_ok=True)
snapshot.write_text(json.dumps(dict(collected_at=datetime.now(timezone.utc).isoformat(),
                                    containers=[dict(id="a"*64, name="fixture", state="running")])))


def event(stream):
    for line in stream:
        if line.startswith(b"data:"):
            return line[5:].strip().decode()
    raise EOFError("unexpected SSE disconnect")


def check(stack, mode, transport, index):
    headers = {"Authorization": "Bearer " + keys[index], "Content-Type": "application/json",
               "Accept": "application/json, text/event-stream"}
    endpoint = base + "/mcp"
    stream = None
    if transport == "sse":
        stream = stack.enter_context(urlopen(Request(base + "/sse", headers=headers), timeout=10))
        endpoint = urljoin(base + "/sse", event(stream))
        assert endpoint.startswith(base + "/sse?")

    def rpc(method, **params):
        body = json.dumps(dict(id=1, jsonrpc="2.0", method=method, params=params)).encode()
        with urlopen(Request(endpoint, body, headers), timeout=10) as response:
            if stream:
                return json.loads(event(stream))
            if "Mcp-Session-Id" in response.headers:
                headers["Mcp-Session-Id"] = response.headers["Mcp-Session-Id"]
            if response.headers.get_content_type() == "text/event-stream":
                return json.loads(event(response))
            return json.load(response)

    def call(tool, **args):
        return rpc("tools/call", name=tool, arguments=args)

    rpc("initialize", protocolVersion="2025-06-18", capabilities={}, clientInfo=dict(name="scope", version="1"))
    other = dict(headers, Authorization="Bearer " + keys[1-index])
    body = b'{"jsonrpc":"2.0","id":9,"method":"tools/list","params":{}}'
    try:
        with urlopen(Request(endpoint, body, other), timeout=5):
            raise AssertionError("session accepted another scope")
    except HTTPError as exc:
        assert exc.code in (400, 403, 404)
        exc.close()

    names = [t["name"] for t in rpc("tools/list")["result"]["tools"]]
    if mode == "compact":
        assert "list_containers" not in names
        names = call("discover_metrics")["result"]["structuredContent"]["metrics"]
    assert ("list_containers" in names) == (index == 0)
    health = call("get_health_summary")["result"]["structuredContent"]
    assert ("docker" in health["checks"]) == (index == 0)
    if "diagnose_host" in names:
        args = dict(scenario="container_problems", detail="detailed")
        report = (call("diagnose_host", **args) if mode == "full"
                  else call("get_metrics", name="diagnose_host", args=args))
        assert ("fixture" in json.dumps(report)) == (index == 0)
        assert bool(report["result"].get("isError")) == bool(index)
    direct = call("list_containers") if mode == "full" else call("get_metrics", name="list_containers")
    for result in (direct, call("code_mode", steps=[dict(call="list_containers")])):
        failed = "error" in result or result["result"].get("isError", False)
        assert failed == bool(index)
        assert ("fixture" in json.dumps(result)) == (index == 0)


for mode in ("full", "compact"):
    agent = subprocess.Popen(["/agent"], stdout=subprocess.DEVNULL,
                             env=dict(os.environ, DIAG_MODE=mode, DIAG_TRANSPORT="both",
                                      DIAGNOSTIC_API_KEYS_FILE=str(path)))
    try:
        time.sleep(1)
        for transport in ("streamable", "sse"):
            with ExitStack() as stack:
                for index in range(2):
                    check(stack, mode, transport, index)
            print(mode, transport, "scope isolation OK")
        previous = path.read_text()
        path.write_text("sha256:invalid")
        agent.send_signal(signal.SIGHUP)
        time.sleep(0.3)
        with ExitStack() as stack:
            check(stack, mode, "streamable", 0)
        keys.reverse()
        path.write_text("\n".join(scope + "sha256:" + sha256(key.encode()).hexdigest()
                                 for scope, key in zip(["", "linux:"], keys)))
        agent.send_signal(signal.SIGHUP)
        time.sleep(0.5)
        with ExitStack() as stack:
            for index in range(2):
                check(stack, mode, "streamable", index)
        keys.reverse()
        path.write_text(previous)
        print(mode, "invalid reload rejected and scope swap OK")
    finally:
        agent.terminate()
        agent.wait(timeout=10)
