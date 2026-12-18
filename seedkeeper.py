"""A one-shot, non-destructive planner for Transmission."""

import argparse
import base64
import datetime as dt
import http.client
import json
import math
import os
import random
import re
import sys
from urllib.parse import urlsplit


class Client:
    def __init__(self, url):
        u = urlsplit(url)
        if not u.hostname or u.username is not None or u.query or u.fragment:
            raise ValueError("Use an RPC URL without credentials, query or fragment")
        if u.scheme == "https":
            transport = http.client.HTTPSConnection
        elif u.scheme == "http" and u.hostname in ("localhost", "127.0.0.1", "::1"):
            transport = http.client.HTTPConnection
        else:
            raise ValueError("Remote RPC requires HTTPS")
        self.conn = transport(u.hostname, u.port, timeout=30)
        self.path = u.path or "/transmission/rpc"
        self.headers = {"Content-Type": "application/json"}
        if "SEEDKEEPER_PASSWORD" in os.environ:
            pair = (
                os.getenv("SEEDKEEPER_USER", "")
                + ":"
                + os.environ["SEEDKEEPER_PASSWORD"]
            )
            self.headers["Authorization"] = (
                "Basic " + base64.b64encode(pair.encode()).decode()
            )

    def call(self, method, **args):
        body = json.dumps({"method": method, "arguments": args})
        for _ in range(2):
            self.conn.request("POST", self.path, body, self.headers)
            r = self.conn.getresponse()
            data = r.read()
            key = "X-Transmission-Session-Id"
            if r.status == 409 and r.getheader(key):
                self.headers[key] = r.getheader(key)
                continue
            if r.status != 200:
                raise ValueError(f"RPC HTTP {r.status}")
            result = json.loads(data)
            if result["result"] != "success":
                raise ValueError(f"{method} failed")
            return result["arguments"]
        raise ValueError("Transmission session negotiation failed")


def digest(value):
    if not re.fullmatch("[a-fA-F0-9]{40}", value):
        raise ValueError("Expected a full v1 info hash")
    return value.lower()


def count(n):
    if type(n) is not int or n < 0:
        raise ValueError("Expected nonnegative integer")
    return n


def catalog(feed, now):
    stamp = dt.datetime.fromisoformat(feed["stats"]["scrape_time"])
    if not dt.timedelta() <= now - stamp <= dt.timedelta(hours=18):
        raise ValueError("Feed stale or future dated")
    rows = {}
    for r in feed["rows"]:
        h = digest(r["btih"])
        if h in rows:
            raise ValueError("Duplicate feed hash")
        size = r["data_size_gb"]
        if type(size) in (float, int) and size == 0:
            continue
        if type(size) not in (int, float) or not 0 < size < 2**30:
            raise ValueError("Invalid GiB estimate")
        rows[h] = (count(r["live_seeders"]), math.ceil((size + 0.01) * 1.01 * 2**30))
    return rows


def plan(rows, inventory, free, reserve, limit):
    seen = set()
    budget = count(free) - count(reserve)
    for t in inventory:
        h = digest(t["hashString"])
        seen.add(h)
        if t["metadataPercentComplete"] == 1:
            budget -= count(t["leftUntilDone"])
        elif h in rows:
            budget -= rows[h][1]
        else:
            raise ValueError("Cannot budget a pending magnet absent from feed")
    choices = [h for h, (n, _) in rows.items() if h not in seen and 0 < n <= limit]
    random.shuffle(choices)
    choices.sort(key=lambda h: rows[h][0])
    selected = []
    for h in choices:
        n, size = rows[h]
        if size <= budget:
            selected.append({"btih": h, "seeders": n, "estimated_bytes": size})
            budget -= size
    return {"selected": selected, "remaining_bytes": budget}


def run(client, feed, reserve, limit, apply=False, start=False):
    rows = catalog(feed, dt.datetime.now(dt.UTC))
    fields = ["hashString", "metadataPercentComplete", "leftUntilDone"]
    inventory = client.call("torrent-get", fields=fields)["torrents"]
    free = client.call("session-get")["download-dir-free-space"]
    result = plan(rows, inventory, free, reserve, limit)
    if apply:
        for item in result["selected"]:
            h = item["btih"]
            reply = client.call(
                "torrent-add", filename="magnet:?xt=urn:btih:" + h, paused=not start
            )
            if "torrent-duplicate" in reply:
                item["result"] = "duplicate"
            elif digest(reply["torrent-added"]["hashString"]) == h:
                item["result"] = "requested" if start else "paused"
            else:
                raise ValueError("Unexpected response hash")
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=["plan", "apply"])
    parser.add_argument("feed", help="Local JSON snapshot")
    parser.add_argument("--reserve-gib", type=int, required=True)
    parser.add_argument("--max-seeders", type=int, default=2)
    parser.add_argument(
        "--start", action="store_true", help="Allow new transfers during apply"
    )
    args = parser.parse_args()
    if args.start and args.action != "apply":
        parser.error("--start requires apply")
    try:
        client = Client(
            os.getenv("SEEDKEEPER_RPC", "http://127.0.0.1:9091/transmission/rpc")
        )
        with open(args.feed, encoding="utf8") as f:
            result = run(
                client,
                json.load(f),
                args.reserve_gib * 2**30,
                count(args.max_seeders),
                args.action == "apply",
                args.start,
            )
        print(json.dumps(result, indent=2))
    except (
        OSError,
        http.client.HTTPException,
        ValueError,
        KeyError,
        TypeError,
        OverflowError,
    ) as exc:
        sys.exit(f"Seedkeeper failed ({exc}). Check inventory before retrying.")


if __name__ == "__main__":
    main()
