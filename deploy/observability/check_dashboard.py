#!/usr/bin/env python3
"""Runs every query of the provisioned Grafana dashboard through Grafana's own query API and
reports which panels return data (used to verify "the dashboard shows all pilot metrics").

    GRAFANA_URL=http://localhost:3000 GRAFANA_PASSWORD=... python3 check_dashboard.py [--minutes 60]
"""

import argparse
import base64
import json
import os
import re
import sys
import time
import urllib.request

URL = os.environ.get("GRAFANA_URL", "http://localhost:3000").rstrip("/")
AUTH = "Basic " + base64.b64encode(f"admin:{os.environ['GRAFANA_PASSWORD']}".encode()).decode()


def call(path, body=None):
    req = urllib.request.Request(URL + path, data=json.dumps(body).encode() if body else None,
                                 headers={"Authorization": AUTH, "Content-Type": "application/json"},
                                 method="POST" if body else "GET")
    with urllib.request.urlopen(req, timeout=30) as r:
        return json.load(r)


def has_data(resp):
    for res in resp.get("results", {}).values():
        if res.get("error"):
            return False, res["error"][:120]
        for frame in res.get("frames", []):
            values = frame.get("data", {}).get("values", [])
            if len(values) >= 2 and any(v is not None for v in values[-1]):
                return True, ""
    return False, "empty"


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--minutes", type=int, default=60)
    ap.add_argument("--allow-empty", default="", help="regex of panel titles that may legitimately be empty "
                    "(e.g. a warnings/errors log panel on a healthy system)")
    args = ap.parse_args()
    dash = call("/api/dashboards/uid/media-service-pilot")["dashboard"]
    now = int(time.time() * 1000)
    ok_all = True
    for p in dash["panels"]:
        if p["type"] == "row":
            print(f"\n## {p['title']}")
            continue
        queries = [dict(t, intervalMs=15000, maxDataPoints=300) for t in p.get("targets", [])]
        if p["type"] == "logs":
            for q in queries:
                q["queryType"] = "range"
        resp = call("/api/ds/query", {"from": str(now - args.minutes * 60000), "to": str(now), "queries": queries})
        ok, why = has_data(resp)
        allowed = bool(args.allow_empty) and re.search(args.allow_empty, p["title"]) is not None
        if not ok and allowed:
            why += ", allowed"
        ok_all &= ok or allowed
        print(f"  [{'data' if ok else 'NO DATA'}] {p['title']}" + (f"  ({why})" if why else ""))
    sys.exit(0 if ok_all else 1)


if __name__ == "__main__":
    main()
