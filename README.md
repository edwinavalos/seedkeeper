# Seedkeeper

Seedkeeper reads a local swarm snapshot and asks Transmission how much space is already spoken for. It picks scarce torrents that fit, skips existing info hashes and prints a JSON plan. It never removes torrents or changes client settings.

**Alpha** · Python 3.11+ · standard library only · Transmission legacy HTTP RPC

## Try it

Use a trusted snapshot of material you can distribute. Transmission must be running. For a local client the default endpoint is `http://127.0.0.1:9091/transmission/rpc`.

```sh
git clone https://github.com/edwinavalos/seedkeeper.git
cd seedkeeper
python3 -m venv .venv
. .venv/bin/activate
python -m pip install .
seedkeeper plan snapshot.json --reserve-gib 100
```

For a remote client set `SEEDKEEPER_RPC` to its full HTTPS RPC URL. Provide `SEEDKEEPER_PASSWORD` through your environment or a secret manager. `SEEDKEEPER_USER` defaults to an empty string. Omit both for unauthenticated local RPC. Keep credentials out of URLs and logs.

## Supply a snapshot

Use a local JSON file compatible with the [ATor](https://github.com/Project-ELYX/ATor) row format. This synthetic example illustrates the schema. Supply a real timestamp from your measurement and a full 40-character v1 info hash for each item.

```json
{
  "stats": {"scrape_time": "2026-01-01T12:00:00Z"},
  "rows": [
    {"btih": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "data_size_gb": 2.5, "live_seeders": 1}
  ]
}
```

Snapshots must be timezone-aware and at most 18 hours old. Zero-size rows are skipped. The planner interprets sizes as GiB and adds 0.01 GiB plus 1% per estimate. It subtracts the reserve and outstanding downloads from reported free bytes. Pending magnets need a usable size in the feed. Negative remaining bytes indicate a projected shortfall.

## Stage or start

```sh
seedkeeper apply snapshot.json --reserve-gib 100 --max-seeders 2
```

This adds **paused** magnets. Inspect them in Transmission and resume there. To start newly added items immediately, append `--start` to the initial apply command. Existing items retain their state. Starting can expose your IP to peers and upload data.

Each invocation recalculates the plan. One-seed items come before two-seed items by default, with randomized ties to spread volunteers across swarms. A preview and subsequent apply can differ. Narrow the input file to restrict selection. Items reporting zero seeds are excluded. Seedkeeper constructs hash-only magnets and ignores feed URLs. Enable DHT for peer discovery.

## Operational limits

- Use one writer and one download filesystem. The reserve is an estimate. Quotas, preallocation, concurrent writes and inaccurate feed sizes can affect it. Set a filesystem quota if you need a hard limit.
- An interrupted apply can leave a partial batch. Check the client and rerun with the same snapshot. Full hash matching skips existing entries.
- This is a one-shot CLI. Schedule nonoverlapping runs externally and refresh the snapshot separately. No deletion, feed hosting or continuous monitoring is included.
- Treat JSON output as private inventory. Use synthetic fixtures for bug reports.

Run `python -m unittest -v` from the checkout. Tests use simulated RPC and require no live client. Contributions with a regression test are welcome.

[MIT license](LICENSE)
