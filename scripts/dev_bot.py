#!/usr/bin/env python3
"""Keep the MAX dev-simulator stdin open and forward TCP lines to it.

Native Windows binaries cannot read MSYS named pipes (FIFOs), so dev-up.sh uses
this small stdlib-only supervisor instead.
"""

import argparse
import socket
import subprocess
import sys
import threading


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--port-file", required=True)
    parser.add_argument("--child-pid-file", required=True)
    parser.add_argument("--log", required=True)
    parser.add_argument("cmd", nargs=argparse.REMAINDER)
    args = parser.parse_args()
    cmd = args.cmd[1:] if args.cmd[:1] == ["--"] else args.cmd
    if not cmd:
        parser.error("missing bot command after --")

    with open(args.log, "wb") as log_file:
        proc = subprocess.Popen(
            cmd, stdin=subprocess.PIPE, stdout=log_file, stderr=subprocess.STDOUT
        )
        with open(args.child_pid_file, "w", encoding="utf-8") as fh:
            fh.write(str(proc.pid))

        server = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
        server.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        server.bind(("127.0.0.1", 0))
        server.listen(8)
        with open(args.port_file, "w", encoding="utf-8") as fh:
            fh.write(str(server.getsockname()[1]))

        def serve() -> None:
            while True:
                try:
                    conn, _ = server.accept()
                except OSError:
                    return
                with conn:
                    chunks = []
                    while True:
                        chunk = conn.recv(4096)
                        if not chunk:
                            break
                        chunks.append(chunk)
                    if proc.poll() is None and proc.stdin is not None:
                        try:
                            proc.stdin.write(b"".join(chunks))
                            proc.stdin.flush()
                        except (BrokenPipeError, OSError):
                            return

        thread = threading.Thread(target=serve, daemon=True)
        thread.start()
        try:
            return proc.wait()
        finally:
            server.close()
            if proc.poll() is None:
                proc.terminate()


if __name__ == "__main__":
    sys.exit(main())
