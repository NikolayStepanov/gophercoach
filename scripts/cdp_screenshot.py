#!/usr/bin/env python3
"""Authenticated headless-Chrome screenshots via raw CDP (Python stdlib only)."""

import argparse
import base64
import hashlib
import hmac
import json
import os
import shutil
import socket
import struct
import subprocess
import tempfile
import time
import urllib.parse


def b64raw(data: bytes) -> str:
    return base64.urlsafe_b64encode(data).rstrip(b"=").decode("ascii")


def sign_value(secret: str, value: str, ttl: int = 3600) -> str:
    payload = f"{value}|{int(time.time()) + ttl}".encode("utf-8")
    sig = hmac.new(secret.encode("utf-8"), payload, hashlib.sha256).digest()
    return f"{b64raw(payload)}.{b64raw(sig)}"


class WebSocket:
    def __init__(self, url: str, timeout: float = 30.0) -> None:
        parsed = urllib.parse.urlparse(url)
        self.sock = socket.create_connection((parsed.hostname, parsed.port), timeout=timeout)
        key = base64.b64encode(os.urandom(16)).decode("ascii")
        path = parsed.path + (f"?{parsed.query}" if parsed.query else "")
        req = (
            f"GET {path} HTTP/1.1\r\n"
            f"Host: {parsed.hostname}:{parsed.port}\r\n"
            "Upgrade: websocket\r\n"
            "Connection: Upgrade\r\n"
            f"Sec-WebSocket-Key: {key}\r\n"
            "Sec-WebSocket-Version: 13\r\n\r\n"
        )
        self.sock.sendall(req.encode("ascii"))
        resp = b""
        while b"\r\n\r\n" not in resp:
            chunk = self.sock.recv(4096)
            if not chunk:
                raise ConnectionError("websocket handshake failed")
            resp += chunk
        if b" 101 " not in resp.split(b"\r\n", 1)[0]:
            raise ConnectionError(f"unexpected handshake response: {resp[:120]!r}")

    def _recv_exact(self, n: int) -> bytes:
        buf = bytearray()
        while len(buf) < n:
            chunk = self.sock.recv(n - len(buf))
            if not chunk:
                raise ConnectionError("websocket closed")
            buf.extend(chunk)
        return bytes(buf)

    def _send_frame(self, opcode: int, payload: bytes) -> None:
        header = bytearray([0x80 | opcode])
        n = len(payload)
        if n < 126:
            header.append(0x80 | n)
        elif n <= 0xFFFF:
            header.append(0x80 | 126)
            header.extend(struct.pack("!H", n))
        else:
            header.append(0x80 | 127)
            header.extend(struct.pack("!Q", n))
        mask = os.urandom(4)
        header.extend(mask)
        masked = bytes(b ^ mask[i % 4] for i, b in enumerate(payload))
        self.sock.sendall(bytes(header) + masked)

    def send_text(self, text: str) -> None:
        self._send_frame(1, text.encode("utf-8"))

    def recv_text(self) -> str:
        parts = []
        while True:
            b1, b2 = self._recv_exact(2)
            fin = b1 & 0x80
            opcode = b1 & 0x0F
            masked = b2 & 0x80
            length = b2 & 0x7F
            if length == 126:
                length = struct.unpack("!H", self._recv_exact(2))[0]
            elif length == 127:
                length = struct.unpack("!Q", self._recv_exact(8))[0]
            mask = self._recv_exact(4) if masked else None
            payload = self._recv_exact(length) if length else b""
            if mask:
                payload = bytes(b ^ mask[i % 4] for i, b in enumerate(payload))
            if opcode == 9:
                self._send_frame(10, payload)
                continue
            if opcode == 10:
                continue
            if opcode == 8:
                raise ConnectionError("websocket close frame received")
            if opcode in (0, 1, 2):
                parts.append(payload)
                if fin:
                    return b"".join(parts).decode("utf-8")

    def close(self) -> None:
        try:
            self.sock.close()
        except OSError:
            pass


class CDP:
    def __init__(self, ws_url: str) -> None:
        self.ws = WebSocket(ws_url)
        self.next_id = 1
        self.events = []

    def call(self, method: str, params=None, session_id=None):
        msg_id = self.next_id
        self.next_id += 1
        msg = {"id": msg_id, "method": method, "params": params or {}}
        if session_id:
            msg["sessionId"] = session_id
        self.ws.send_text(json.dumps(msg))
        while True:
            data = json.loads(self.ws.recv_text())
            if data.get("id") == msg_id:
                if "error" in data:
                    raise RuntimeError(f"CDP {method}: {data['error']}")
                return data.get("result", {})
            if "method" in data:
                self.events.append(data)

    def wait_event(self, method: str, session_id=None, timeout: float = 15.0):
        deadline = time.monotonic() + timeout
        while True:
            for i, ev in enumerate(self.events):
                if ev["method"] == method and ev.get("sessionId") == session_id:
                    return self.events.pop(i)["params"]
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                raise TimeoutError(f"timed out waiting for {method}")
            self.ws.sock.settimeout(remaining)
            data = json.loads(self.ws.recv_text())
            if data.get("method") == method and data.get("sessionId") == session_id:
                return data.get("params", {})
            if "method" in data:
                self.events.append(data)


def launch_chrome(chrome: str, profile_dir: str, width: int, height: int):
    args = [
        chrome,
        "--headless=new",
        "--disable-gpu",
        "--no-first-run",
        "--no-default-browser-check",
        "--hide-scrollbars",
        "--mute-audio",
        "--remote-debugging-port=0",
        f"--user-data-dir={profile_dir}",
        f"--window-size={width},{height}",
        "about:blank",
    ]
    kwargs = {"stdout": subprocess.DEVNULL, "stderr": subprocess.DEVNULL}
    if os.name == "nt":
        kwargs["creationflags"] = getattr(subprocess, "CREATE_NO_WINDOW", 0)
    proc = subprocess.Popen(args, **kwargs)
    port_file = os.path.join(profile_dir, "DevToolsActivePort")
    deadline = time.monotonic() + 20
    while time.monotonic() < deadline:
        if proc.poll() is not None:
            raise RuntimeError(f"Chrome exited with code {proc.returncode}")
        if os.path.exists(port_file):
            try:
                lines = open(port_file, encoding="utf-8").read().splitlines()
                if len(lines) >= 2 and lines[0].strip():
                    return proc, f"ws://127.0.0.1:{lines[0].strip()}{lines[1].strip()}"
            except OSError:
                pass
        time.sleep(0.1)
    proc.kill()
    raise TimeoutError("Chrome DevToolsActivePort did not appear")


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("spec", help="Path to JSON screenshot spec")
    args = parser.parse_args()

    with open(args.spec, encoding="utf-8") as fh:
        spec = json.load(fh)

    shots = spec["shots"]
    width = max(s.get("width", 1440) for s in shots)
    height = max(s.get("height", 900) for s in shots)
    profile_dir = tempfile.mkdtemp(prefix="gophercoach-chrome-")
    proc = None
    cdp = None
    try:
        proc, ws_url = launch_chrome(spec["chrome"], profile_dir, width, height)
        cdp = CDP(ws_url)
        target = cdp.call("Target.createTarget", {"url": "about:blank"})["targetId"]
        session_id = cdp.call(
            "Target.attachToTarget", {"targetId": target, "flatten": True}
        )["sessionId"]
        cdp.call("Page.enable", session_id=session_id)
        cdp.call("Runtime.enable", session_id=session_id)
        cdp.call("Network.enable", session_id=session_id)

        saved = []
        for shot in shots:
            w = shot.get("width", 1440)
            h = shot.get("height", 900)
            cdp.call(
                "Emulation.setDeviceMetricsOverride",
                {"width": w, "height": h, "deviceScaleFactor": 1, "mobile": False},
                session_id=session_id,
            )
            auth = shot.get("auth")
            if auth:
                if auth["role"] == "teacher":
                    cookie_name, cookie_value = "gophercoach_teacher", "teacher"
                else:
                    cookie_name, cookie_value = "gophercoach_session", auth["code"]
                cdp.call(
                    "Network.setCookie",
                    {
                        "name": cookie_name,
                        "value": sign_value(spec["secret"], cookie_value),
                        "url": shot["url"],
                        "path": "/",
                        "httpOnly": True,
                        "sameSite": "Lax",
                    },
                    session_id=session_id,
                )

            cdp.events.clear()
            cdp.call("Page.navigate", {"url": shot["url"]}, session_id=session_id)
            cdp.wait_event("Page.loadEventFired", session_id=session_id)
            time.sleep(shot.get("settle_ms", 700) / 1000.0)

            if shot.get("js"):
                result = cdp.call(
                    "Runtime.evaluate",
                    {"expression": shot["js"], "awaitPromise": True, "returnByValue": True},
                    session_id=session_id,
                )
                if "exceptionDetails" in result:
                    raise RuntimeError(f"JS failed in {shot['name']}: {result['exceptionDetails']}")
                time.sleep(shot.get("after_js_ms", 500) / 1000.0)

            png = base64.b64decode(
                cdp.call("Page.captureScreenshot", {"format": "png"}, session_id=session_id)["data"]
            )
            os.makedirs(os.path.dirname(os.path.abspath(shot["out"])), exist_ok=True)
            with open(shot["out"], "wb") as fh:
                fh.write(png)
            saved.append({"name": shot["name"], "out": shot["out"], "bytes": len(png)})

        print(json.dumps(saved, ensure_ascii=False, indent=2))
        return 0
    finally:
        if cdp:
            cdp.ws.close()
        if proc and proc.poll() is None:
            proc.terminate()
            try:
                proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                proc.kill()
        shutil.rmtree(profile_dir, ignore_errors=True)


if __name__ == "__main__":
    raise SystemExit(main())
