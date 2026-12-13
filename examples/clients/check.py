"""Exercise a Diagnosis Streamable HTTP session over a local tunnel."""
from http.client import HTTPConnection
from itertools import count
import json
import os


def check(token):
    headers = {"Authorization": "Bearer " + token, "Content-Type": "application/json",
               "Accept": "application/json, text/event-stream"}
    ids = count(1)

    def send(method, body=None):
        # Connect directly to loopback. Never send credentials through a proxy or redirect.
        conn = HTTPConnection("127.0.0.1", 18443, timeout=15)
        try:
            conn.request(method, "/mcp", body, headers)
            response = conn.getresponse()
            if response.status not in (200, 202, 204):
                raise RuntimeError(f"MCP HTTP {response.status}")
            session = response.getheader("Mcp-Session-Id")
            if session:
                headers["Mcp-Session-Id"] = session
            data = response.read(2**20 + 1)
            if len(data) > 2**20:
                raise RuntimeError("Response exceeds the example's 1 MiB limit")
            if response.headers.get_content_type() == "text/event-stream":
                for line in data.splitlines():
                    if line.startswith(b"data:"):
                        message = json.loads(line[5:])
                        if "id" in message:
                            return message
                raise RuntimeError("Missing MCP response")
            return json.loads(data) if data else None
        finally:
            conn.close()

    def rpc(method, **params):
        request_id = next(ids)
        body = dict(jsonrpc="2.0", id=request_id, method=method, params=params)
        response = send("POST", json.dumps(body))
        if not response or response.get("id") != request_id or "error" in response:
            raise RuntimeError(f"MCP request failed for {method}")
        result = response["result"]
        if result.get("isError"):
            raise RuntimeError(f"Tool call failed for {params['name']}")
        return result

    try:
        hello = rpc("initialize", protocolVersion="2025-06-18", capabilities={},
                    clientInfo={"name": "diagnosis-check", "version": "1"})
        headers["MCP-Protocol-Version"] = hello["protocolVersion"]
        send("POST", json.dumps(dict(jsonrpc="2.0", method="notifications/initialized")))
        tools = rpc("tools/list")["tools"]
        if not all(t.get("annotations", {}).get("readOnlyHint") is True for t in tools):
            raise RuntimeError("A tool lacks the expected read-only annotation")
        names = {t["name"] for t in tools}
        rpc("tools/call", name="get_health_summary", arguments={"detail": "summary"})
        args = {"scenario": "memory_pressure", "only_problems": True}
        if "diagnose_host" in names:
            rpc("tools/call", name="diagnose_host", arguments=args)
        else:
            catalog = rpc("tools/call", name="discover_metrics", arguments={})
            if "diagnose_host" not in catalog["structuredContent"]["metrics"]:
                raise RuntimeError("Diagnosis scenario unavailable")
            rpc("tools/call", name="get_metrics", arguments={"name": "diagnose_host", "args": args})
        return len(names)
    finally:
        if "Mcp-Session-Id" in headers:
            send("DELETE")


if __name__ == "__main__":
    print(f"Session OK, {check(os.environ['DIAGNOSIS_TOKEN'])} tools, health and memory checks passed")
