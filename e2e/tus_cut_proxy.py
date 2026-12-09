"""A TLS reverse proxy that breaks tus uploads the way a real proxy chain does (ADR 0015).

  python3 e2e/tus_cut_proxy.py --listen 127.0.0.1:9443 --upstream 127.0.0.1:18080 \
      --cert cert.pem --key key.pem --log cuts.jsonl [--cut 0.3,0.7] [--mbps 0]

Everything is passed through unchanged (plus X-Forwarded-Proto/For), except that, per
upload, the first PATCH that crosses each --cut fraction of the upload is broken mid-chunk:

  1. half of the PATCH body is forwarded to the API;
  2. the next quarter is read from the browser and kept ("bytes still inside the proxies");
  3. the browser's connection is reset (TCP RST): the browser sees a network error;
  4. the kept bytes trickle to the API afterwards, and the upstream connection then stays open
     and silent for --hold seconds before it is closed: the stale PATCH is still alive on the
     server while the browser already retries.

Without a tus locker the retry races the stale PATCH: 409 or a corrupted file. --mbps
throttles every connection (both directions) to simulate a slow link. Each event is appended
to --log as one JSON line (patch, head, cut).
"""

import argparse
import asyncio
import base64
import json
import socket
import ssl
import struct
import time

ARGS = None
SIZES = {}   # upload id -> Upload-Length
CUTS = {}    # upload id -> set of fractions already used


def log(**ev):
    ev["t"] = round(time.time(), 3)
    with open(ARGS.log, "a") as f:
        f.write(json.dumps(ev) + "\n")


class Bucket:
    """Token bucket shared by both directions of one connection (bytes per second)."""

    def __init__(self, mbps):
        self.rate = mbps * 1_000_000 / 8 if mbps else 0
        self.t = time.monotonic()
        self.tokens = 0.0

    async def take(self, n):
        if not self.rate:
            return
        while True:
            now = time.monotonic()
            self.tokens = min(self.rate, self.tokens + (now - self.t) * self.rate)
            self.t = now
            if self.tokens >= n or self.tokens >= self.rate:
                self.tokens -= n
                return
            await asyncio.sleep(min(0.05, (n - self.tokens) / self.rate))


async def pump(reader, writer, bucket):
    try:
        while True:
            data = await reader.read(65536)
            if not data:
                break
            await bucket.take(len(data))
            writer.write(data)
            await writer.drain()
    except (ConnectionError, asyncio.CancelledError, ssl.SSLError):
        pass
    finally:
        try:
            writer.close()
        except Exception:
            pass


def upload_id(path):
    parts = path.split("?")[0].rstrip("/").split("/")
    return parts[-1] if len(parts) >= 4 else ""


def reset(writer):
    """Close with RST instead of FIN: what a dropped mobile/Wi-Fi link looks like."""
    sock = writer.get_extra_info("socket")
    if sock is not None:
        try:
            sock.setsockopt(socket.SOL_SOCKET, socket.SO_LINGER, struct.pack("ii", 1, 0))
        except OSError:
            pass
    writer.transport.abort()


async def handle(creader, cwriter):
    peer = cwriter.get_extra_info("peername")
    try:
        ureader, uwriter = await asyncio.open_connection(*ARGS.upstream)
    except OSError as e:
        log(event="upstream-error", error=repr(e)[:200])
        cwriter.close()
        return
    bucket = Bucket(ARGS.mbps)
    back = asyncio.create_task(pump(ureader, cwriter, bucket))
    try:
        while True:
            try:
                head = await creader.readuntil(b"\r\n\r\n")
            except (asyncio.IncompleteReadError, asyncio.LimitOverrunError, ConnectionError, ssl.SSLError):
                break
            lines = head.decode("latin-1").split("\r\n")
            method, path, _ = lines[0].split(" ", 2)
            hdrs = {}
            for ln in lines[1:]:
                if ":" in ln:
                    k, v = ln.split(":", 1)
                    hdrs[k.strip().lower()] = v.strip()
            extra = f"X-Forwarded-Proto: https\r\nX-Forwarded-For: {peer[0]}\r\n"
            head = head[:-2] + extra.encode() + b"\r\n"
            length = int(hdrs.get("content-length", "0") or 0)
            tus = path.startswith("/v1/uploads")
            uid = upload_id(path) if tus else ""

            if tus and method == "POST":
                meta = dict(p.split(" ", 1) for p in hdrs.get("upload-metadata", "").split(",") if " " in p)
                vid = base64.b64decode(meta.get("video_id", meta.get("track_id", ""))).decode() if meta else ""
                if vid and hdrs.get("upload-length"):
                    SIZES[vid] = int(hdrs["upload-length"])
            if tus and method == "HEAD":
                log(event="head", upload=uid)

            cut = None
            if tus and method == "PATCH":
                off = int(hdrs.get("upload-offset", "0"))
                log(event="patch", upload=uid, offset=off, length=length)
                size = SIZES.get(uid)
                if size and length >= 1024:
                    done = CUTS.setdefault(uid, set())
                    for frac in ARGS.cut:
                        if frac not in done and off <= frac * size < off + length:
                            done.add(frac)
                            cut = (frac, off)
                            break

            await bucket.take(len(head))
            uwriter.write(head)
            if cut is None:
                left = length
                while left > 0:
                    data = await creader.read(min(65536, left))
                    if not data:
                        raise ConnectionError("client closed mid-body")
                    await bucket.take(len(data))
                    uwriter.write(data)
                    await uwriter.drain()
                    left -= len(data)
                continue

            # ---- break this PATCH ---------------------------------------------------------
            frac, off = cut
            first, kept_n = length // 2, length // 4
            sent = 0
            while sent < first:
                data = await creader.read(min(65536, first - sent))
                if not data:
                    raise ConnectionError("client closed mid-body")
                uwriter.write(data)
                await uwriter.drain()
                sent += len(data)
            kept = b""
            while len(kept) < kept_n:
                data = await creader.read(min(65536, kept_n - len(kept)))
                if not data:
                    break
                kept += data
            back.cancel()
            reset(cwriter)
            log(event="cut", upload=uid, fraction=frac, offset=off, length=length, forwarded=first, kept=len(kept))
            for i in range(0, len(kept), 65536):  # the proxies drain what they still hold
                try:
                    uwriter.write(kept[i:i + 65536])
                    await uwriter.drain()
                except ConnectionError:
                    break
                await asyncio.sleep(0.01)
            await asyncio.sleep(ARGS.hold)          # ... then the stale request hangs
            log(event="stale-closed", upload=uid, fraction=frac)
            break
    except (ConnectionError, ssl.SSLError, ValueError) as e:
        log(event="conn-error", error=repr(e)[:200])
    finally:
        back.cancel()
        try:
            uwriter.close()
        except Exception:
            pass
        try:
            cwriter.close()
        except Exception:
            pass


async def main():
    ctx = ssl.create_default_context(ssl.Purpose.CLIENT_AUTH)
    ctx.load_cert_chain(ARGS.cert, ARGS.key)
    ctx.set_alpn_protocols(["http/1.1"])
    host, port = ARGS.listen
    srv = await asyncio.start_server(handle, host, port, ssl=ctx, limit=1 << 20)
    print(f"tus-cut-proxy on https://{host}:{port} -> {ARGS.upstream}", flush=True)
    async with srv:
        await srv.serve_forever()


def hostport(s):
    h, p = s.rsplit(":", 1)
    return h, int(p)


if __name__ == "__main__":
    ap = argparse.ArgumentParser()
    ap.add_argument("--listen", type=hostport, required=True)
    ap.add_argument("--upstream", type=hostport, required=True)
    ap.add_argument("--cert", required=True)
    ap.add_argument("--key", required=True)
    ap.add_argument("--log", required=True)
    ap.add_argument("--cut", type=lambda s: [float(x) for x in s.split(",") if x], default=[0.3, 0.7])
    ap.add_argument("--hold", type=float, default=20.0)
    ap.add_argument("--mbps", type=float, default=0.0)
    ARGS = ap.parse_args()
    asyncio.run(main())
