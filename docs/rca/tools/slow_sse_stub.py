#!/usr/bin/env python3
"""慢速 SSE 上游桩：模拟「先吐一点、然后静默 N 秒、再收尾/断连」的上游。

GET/POST /v1/*   行为由 query 或 header 控制：
  ?mode=ok     静默后正常收尾（含 usage + [DONE]）
  ?mode=cut    静默后直接断开连接（不发终止 chunk，模拟 A6 截断）
  ?silent=12   静默秒数，默认 12（> 网关 10s keepalive）
"""
import json
import os
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import urlparse, parse_qs

PORT = int(os.environ.get("PORT", "18080"))
MODEL = "deepseek-v4.1-flash-1017"
DEFAULT_DELAY = float(os.environ.get("STUB_DELAY", "0"))


def chunk(content=None, finish=None, **extra):
    delta = {} if content is None else {"content": content}
    if finish:
        delta = {}
    obj = {
        "id": "chatcmpl-stub",
        "object": "chat.completion.chunk",
        "created": int(time.time()),
        "model": MODEL,
        "choices": [{"index": 0, "delta": delta, "finish_reason": finish}],
    }
    obj.update(extra)
    return "data: " + json.dumps(obj, ensure_ascii=False) + "\n\n"


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, fmt, *args):
        print("[stub] " + fmt % args, flush=True)

    def _params(self):
        q = parse_qs(urlparse(self.path).query)
        mode = (q.get("mode") or ["ok"])[0]
        silent = float((q.get("silent") or ["12"])[0])
        return mode, silent

    def do_GET(self):
        if self.path.startswith("/health"):
            self.send_response(200)
            self.send_header("Content-Length", "2")
            self.end_headers()
            self.wfile.write(b"ok")
            return
        if self.path.startswith("/v1/models"):
            body = json.dumps({"object": "list", "data": [{"id": MODEL, "object": "model"}]}).encode()
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
            return
        self.send_error(404)

    def do_POST(self):
        length = int(self.headers.get("Content-Length") or 0)
        body = self.rfile.read(length) if length else b""
        mode, silent = self._params()
        # 便于经网关调用时覆盖行为：body 里塞 "stub_mode"/"stub_silent"
        try:
            parsed = json.loads(body or b"{}")
        except ValueError:
            parsed = {}
        if DEFAULT_DELAY > 0:
            time.sleep(DEFAULT_DELAY)
        if isinstance(parsed, dict):
            if parsed.get("stub_mode"):
                mode = str(parsed["stub_mode"])
            if parsed.get("stub_silent") is not None:
                silent = float(parsed["stub_silent"])
            if parsed.get("stub_delay"):
                # 连响应头都推迟，用来测「回源首字节超时」
                time.sleep(float(parsed["stub_delay"]))

        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Cache-Control", "no-cache")
        self.send_header("X-Request-Id", "stub-request-id")
        # 用 chunked，模拟真实上游的流式传输
        self.send_header("Transfer-Encoding", "chunked")
        self.end_headers()
        self._chunk_out(chunk("Now"))
        self.wfile.flush()
        print(f"[stub] sent first chunk, sleeping {silent}s (mode={mode})", flush=True)
        time.sleep(silent)

        if mode == "cut":
            print("[stub] cutting connection without terminating chunk", flush=True)
            # 不写终止 chunk，直接关 socket → 客户端读到 EOF
            try:
                self.connection.close()
            except OSError:
                pass
            self.close_connection = True
            return

        for piece in (" this is the rest", " of the reply."):
            self._chunk_out(chunk(piece))
        self._chunk_out(chunk(None, "stop"))
        self._chunk_out(
            "data: "
            + json.dumps(
                {
                    "id": "chatcmpl-stub",
                    "object": "chat.completion.chunk",
                    "model": MODEL,
                    "choices": [],
                    "usage": {
                        "prompt_tokens": 10,
                        "completion_tokens": 9,
                        "total_tokens": 19,
                    },
                }
            )
            + "\n\n"
        )
        self._chunk_out("data: [DONE]\n\n")
        self._chunk_out(None, raw_end=True)

    def _chunk_out(self, payload, raw_end=False):
        if raw_end:
            self.wfile.write(b"0\r\n\r\n")
            self.wfile.flush()
            return
        data = payload.encode()
        self.wfile.write(b"%x\r\n" % len(data) + data + b"\r\n")
        self.wfile.flush()


if __name__ == "__main__":
    print(f"[stub] listening on 0.0.0.0:{PORT}", flush=True)
    ThreadingHTTPServer(("0.0.0.0", PORT), Handler).serve_forever()
