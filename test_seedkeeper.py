import datetime as dt
import unittest
from unittest.mock import Mock

from seedkeeper import Client, catalog, plan, run

A = "a" * 40
B = "a" * 39 + "b"
C = "c" * 40
G = 2**30


def feed():
    return {
        "stats": {"scrape_time": dt.datetime.now(dt.UTC).isoformat()},
        "rows": [
            {"btih": A, "live_seeders": 1, "data_size_gb": 1, "magnet": "ignored"},
            {"btih": B, "live_seeders": 2, "data_size_gb": 2},
        ],
    }


class Tests(unittest.TestCase):
    def test_priority_and_skip(self):
        rows = {A: (1, 8), B: (2, 2), C: (0, 1)}
        for free, want in [(10, [A]), (9, [B]), (12, [A, B]), (1, [])]:
            self.assertEqual(
                [i["btih"] for i in plan(rows, [], free, 2, 2)["selected"]], want
            )

    def test_partial_and_full_hash(self):
        inv = [
            {"hashString": A.upper(), "metadataPercentComplete": 1, "leftUntilDone": 4}
        ]
        for free, n in [(6, 0), (7, 1)]:
            self.assertEqual(
                len(plan({A: (1, 1), B: (1, 2)}, inv, free, 1, 2)["selected"]), n
            )

    def test_unknown_pending(self):
        with self.assertRaises(ValueError):
            plan({}, [{"hashString": C, "metadataPercentComplete": 0}], 10, 0, 2)

    def test_stale_and_future(self):
        d = feed()
        for delta in [19, -1]:
            with self.assertRaises(ValueError):
                catalog(d, dt.datetime.now(dt.UTC) + dt.timedelta(hours=delta))

    def test_invalid(self):
        for key, value in [
            ("btih", "invalid"),
            ("data_size_gb", float("nan")),
            ("live_seeders", -1),
        ]:
            d = feed()
            d["rows"][0][key] = value
            with self.assertRaises(ValueError):
                catalog(d, dt.datetime.now(dt.UTC))

    def test_zero_size(self):
        d = feed()
        d["rows"][0]["data_size_gb"] = 0
        self.assertNotIn(A, catalog(d, dt.datetime.now(dt.UTC)))

    def test_repeat(self):
        inventory = []

        def call(method, **args):
            if method == "torrent-get":
                return {"torrents": inventory}
            if method == "session-get":
                return {"download-dir-free-space": 4 * G}
            self.assertEqual(method, "torrent-add")
            self.assertEqual(
                args, {"filename": "magnet:?xt=urn:btih:" + A, "paused": True}
            )
            inventory.append({"hashString": A, "metadataPercentComplete": 0})
            return {"torrent-added": {"hashString": A}}

        client = Mock()
        client.call.side_effect = call
        run(client, feed(), G, 2)
        self.assertFalse(inventory)
        run(client, feed(), G, 2, True)
        self.assertEqual(run(client, feed(), G, 2, True)["selected"], [])
        self.assertEqual(len(inventory), 1)

    def test_transport(self):
        for url in ["http://example.org/rpc", "https://user:pass@example.org/rpc"]:
            with self.assertRaises(ValueError):
                Client(url)

    def test_session(self):
        client = Client("http://localhost")
        client.conn = Mock()
        first = Mock(status=409)
        first.getheader.return_value = "test"
        second = Mock(status=200)
        second.read.return_value = b'{"result":"success","arguments":{}}'
        client.conn.getresponse.side_effect = [first, second]
        self.assertEqual(client.call("session-get"), {})
        self.assertEqual(client.headers["X-Transmission-Session-Id"], "test")
