# Seedkeeper

Seedkeeper helps a preservation volunteer decide which scarce torrents fit on a Transmission seedbox. It reads a local swarm snapshot, checks live storage and queued downloads, and returns a JSON plan. It can add the selected magnets paused or request immediate transfers.

**Agents start with [AGENTS.md](AGENTS.md)** for the operating procedure, JSON contract and recovery steps.

## Dashboard preview

The desktop overview shows projected disk space, active transfers and swarm health. All three screenshots use synthetic demo data.

![Seedkeeper desktop overview with disk forecast, transfer rates, seed counts and torrent progress](docs/dashboard.png)

### Mobile

<p>
  <img src="docs/mobile-overview.png" width="300" alt="Mobile overview showing disk space, Transmission activity and swarm health">
  <img src="docs/mobile-torrents.png" width="300" alt="Mobile torrent details filtered to one through five reported seeds, sorted by fewest seeds">
</p>

## First minute

Build from a checkout with Go 1.25+ and Git. The resulting binary has no third-party Go dependencies and needs no Go installation on the machine running it.

```sh
git clone https://github.com/edwinavalos/seedkeeper.git
cd seedkeeper
go build -trimpath -o seedkeeper .
./seedkeeper --help
./seedkeeper demo
```

The demo runs completely offline. Expect one synthetic selection and 1 GiB remaining. To test a local change, run `go test ./...` and `go vet ./...`.

## Read-only dashboard

Preview the page using synthetic data without a feed, network connection to Transmission or credentials.

```sh
./seedkeeper dashboard --demo
```

For a live view, configure Transmission below, then run the following example with your own reserve and capacity.

```sh
./seedkeeper dashboard --reserve-gib 100 --capacity-gib 1024 --feed feed.local.json
```

Open the printed URL in a browser on the same machine. **Keep the live URL private.** Its fragment is a temporary access token. The page removes the fragment and keeps the token in tab session storage. Reopen the original link in a new tab if needed. Stop with Ctrl+C. Use `--port 0` to choose an available loopback port instead of 8080.

- Only the reserve is required for live mode. Free bytes come from Transmission. Supply total capacity in GiB to see estimated used space. Use the actual filesystem or slot limit, which may differ from advertised decimal TB.
- The optional snapshot adds seed counts, archive totals and estimates for unresolved magnets. If it expires or cannot be loaded, the page continues showing client activity and omits unsupported projections. Zero reported seeds is an observation, not proof of data loss.
- The page polls every 30 seconds while visible. Responses are cached for 15 seconds. Supply your own feed updates. No history is stored. A negative margin forecasts a reserve shortfall, without changing the queue.
- Search names, filter by status or scarcity, and sort by progress, rate or size. The demo uses synthetic names. Live views contain private torrent names. Avoid public proxies and shared screenshots.

## Live prerequisites

- A reachable Transmission daemon exposing legacy HTTP RPC with `torrent-get`, `session-get` and, for writes, `torrent-add`. Keep the download directory on one filesystem and use a single writer.
- A current, trusted JSON snapshot in the [ATor](https://github.com/Project-ELYX/ATor) row format. Supply the file locally. Use material you have permission to redistribute.
- A reserve in whole GiB. The CLI estimates capacity and cannot enforce a quota.
- Peer discovery for transfers. Seedkeeper builds hash-only magnets and ignores supplied tracker URLs. Enable DHT for public swarms.

The default endpoint is `http://127.0.0.1:9091/transmission/rpc`. For remote use set `SEEDKEEPER_RPC` to the full HTTPS RPC URL. Supply credentials via environment injection from a secret manager if needed. See [configuration](AGENTS.md#configuration).

```sh
./seedkeeper plan feed.local.json --reserve-gib 100 --max-seeders 2
```

Review the selected hashes and projected remaining bytes. To **add paused** entries with the same settings run the following command.

```sh
./seedkeeper apply feed.local.json --reserve-gib 100 --max-seeders 2
```

Apply recalculates the selection. For exact scope, follow the [filtered snapshot procedure](AGENTS.md#3-plan-then-act-within-scope). If authorized to download and upload immediately, append `--start` to the initial apply. Existing entries are never resumed or removed. Starting transfers can expose your IP to peers.

## Support boundaries

| Supported | Outside current scope |
| --- | --- |
| Transmission legacy RPC, optional Basic auth | Other clients, browser login, pure JSON-RPC 2.0 endpoints |
| v1 40-hex info hashes, hash-only magnets | v2-only torrents, private tracker provisioning |
| Local snapshot, one invocation at a time | Crawling, downloading feeds, daemon scheduling |
| Budget estimates and duplicate checks | Quota enforcement, automatic deletion, swarm coordination |

The Go alpha replaces the original Python CLI. Use the file path immediately after the verb, then flags. Ties now use a stable order per endpoint and optional instance ID. An older installed Python command can shadow the new binary, so use `./seedkeeper` to verify your checkout.

[MIT license](LICENSE)
