#!/usr/bin/env python3
"""Migrate existing lesson videos into media-service.

Input CSV (UTF-8) with header:  lesson_id,title,path
Output: mapping CSV lesson_id,video_id  (import it into the LMS: lessons.media_video_id)

Idempotent and resumable: progress is kept in a JSON state file (written atomically after every
chunk). Re-running skips finished lessons and resumes interrupted uploads where they stopped.

    MEDIA_BASE_URL=https://media.example.com MEDIA_API_KEY=msk_... \
        python3 migrate_existing.py --csv lessons.csv --state state.json --out mapping.csv
"""

import argparse
import csv
import json
import os
import sys
import time

from media_client import MediaClient, MediaError


class SimulatedInterruption(Exception):
    """Raised by --stop-after-bytes to imitate a crash in the middle of an upload."""


def load_state(path):
    if os.path.exists(path):
        with open(path, encoding="utf-8") as f:
            return json.load(f)
    return {}


def save_atomic(path, data):
    tmp = path + ".tmp"
    with open(tmp, "w", encoding="utf-8") as f:
        json.dump(data, f, indent=1)
        f.flush()
        os.fsync(f.fileno())
    os.replace(tmp, path)


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--csv", required=True)
    ap.add_argument("--state", default="migration_state.json")
    ap.add_argument("--out", default="mapping.csv")
    ap.add_argument("--retries", type=int, default=5)
    ap.add_argument("--stop-after-bytes", type=int, default=0, help="testing: abort after sending this many bytes")
    args = ap.parse_args()

    client = MediaClient(os.environ["MEDIA_BASE_URL"], os.environ["MEDIA_API_KEY"])
    state = load_state(args.state)
    with open(args.csv, encoding="utf-8", newline="") as f:
        rows = list(csv.DictReader(f))

    sent = [0]
    failures = 0
    for row in rows:
        lid = row["lesson_id"]
        st = state.setdefault(lid, {})
        if st.get("done"):
            print(f"[skip] lesson {lid}: already migrated as video {st['video_id']}")
            continue

        def persist(_s, lid=lid):
            save_atomic(args.state, state)

        def progress(off, total, lid=lid):
            sent[0] += 1
            if args.stop_after_bytes and off >= args.stop_after_bytes:
                raise SimulatedInterruption(f"simulated interruption at {off}/{total}")
            print(f"  lesson {lid}: {off}/{total} bytes", flush=True)

        for attempt in range(1, args.retries + 1):
            try:
                vid = client.upload_file(row["path"], row["title"], state=st, save_state=persist,
                                         progress=progress, chunk_size=8 * 1024 * 1024)
                print(f"[ok]   lesson {lid} -> video {vid}")
                break
            except (MediaError, OSError) as e:
                if isinstance(e, MediaError) and 400 <= e.status < 500 and e.status not in (408, 409, 429):
                    print(f"[fail] lesson {lid}: {e}", file=sys.stderr)
                    st["error"] = str(e)
                    save_atomic(args.state, state)
                    failures += 1
                    break
                wait = min(60, 2 ** attempt)
                print(f"[retry] lesson {lid}: {e} (attempt {attempt}, waiting {wait}s)", file=sys.stderr)
                time.sleep(wait)
        else:
            failures += 1

    with open(args.out, "w", encoding="utf-8", newline="") as f:
        w = csv.writer(f)
        w.writerow(["lesson_id", "video_id"])
        for lid, st in state.items():
            if st.get("done"):
                w.writerow([lid, st["video_id"]])
    print(f"mapping written to {args.out}; failures: {failures}")
    sys.exit(1 if failures else 0)


if __name__ == "__main__":
    try:
        main()
    except SimulatedInterruption as e:
        print(f"[stop] {e}; state saved, re-run to resume", file=sys.stderr)
        sys.exit(3)
