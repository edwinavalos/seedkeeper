# Seedkeeper

Seedkeeper helps a preservation volunteer decide which scarce torrents fit on a Transmission seedbox. It reads a local swarm snapshot, checks live storage and queued downloads, and returns a JSON plan. It can add the selected magnets paused or request immediate transfers.

**Agents start with [AGENTS.md](AGENTS.md)** for the operating procedure, JSON contract and recovery steps.

## Dashboard preview

Review torrents that need attention, measure full copies in low-seed swarms, and track storage and replication over time. All screenshots use synthetic demo data.

![Seedkeeper desktop overview with preservation impact, attention filters, storage forecast and trend charts](docs/dashboard.png)

### Mobile

<p>
  <img src="docs/mobile-overview.png" width="300" alt="Mobile attention filters, low-seed copies and storage forecast">
  <img src="docs/mobile-torrents.png" width="300" alt="Mobile torrent details with client errors, disconnected peers and missing metadata">
</p>

## Multiple seedboxes

![Three simulated seedboxes showing deduplicated coverage, per-box reserves and transfer rates](docs/fleet.png)

Try `./seedkeeper dashboard --demo-fleet` offline. Open a box for its full dashboard, switch directly between boxes or choose **All boxes**. Counts of unique torrents and unique full seeds use distinct v1 hashes across responding boxes. Entries and full copies count each box independently. A full seed is a verified complete transfer actively seeding with no client error. Free space is summed for display only. Each box retains its own reserve.

Create `fleet.local.json` with a unique lowercase ID and whole GiB reserve per box. Capacity is optional. Use 1–32 entries with IDs starting with a letter and containing only lowercase ASCII letters, digits or underscores, up to 32 characters.

```json
[
  {"id":"cedar","reserve_gib":100,"capacity_gib":1024},
  {"id":"harbor","reserve_gib":200,"capacity_gib":2048}
]
```

```sh
export SEEDKEEPER_CEDAR_RPC=https://cedar.example.org/transmission/rpc
export SEEDKEEPER_HARBOR_RPC=https://harbor.example.org/transmission/rpc
./seedkeeper dashboard --fleet fleet.local.json --feed feed.local.json --history-dir ./trends.local
./seedkeeper plan feed.local.json --fleet fleet.local.json --box cedar
```

Replace the example URLs. Inject optional credentials through `SEEDKEEPER_CEDAR_USER`, `SEEDKEEPER_CEDAR_PASSWORD` and the corresponding variables for each other box. No global credentials are inherited. Give every independent storage slot a distinct endpoint. History is stored under each ID, so keep IDs stable. Use a new ID when changing storage. The optional feed is shared. Unreachable boxes are excluded from totals after a six-second overview deadline. A missing endpoint or invalid configuration stops startup.

Use `--private` for anonymous box labels and torrent names. Plan and apply require one explicit `--box` with `--fleet`, replacing `--reserve-gib`. They inspect and operate on that target alone. There is no broadcast apply or automatic cross-box placement.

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
- The page polls every 30 seconds while visible. Responses are cached for 15 seconds. Supply your own feed updates. Trend history stays in memory by default. A negative margin forecasts a reserve shortfall, without changing the queue.
- Search names, filter by status or scarcity, and sort by progress, rate or size. The demo uses synthetic names. Live views contain private torrent names. Avoid public proxies and shared screenshots.

### Reading the dashboard

| Feature | How to use it |
| --- | --- |
| Needs attention | Click Review to see affected torrents once, or filter by issue. Errors, unknown sizes, disconnected downloads, missing metadata and scarce torrents without a full seed can overlap. Zero peers describes the current sample. |
| Preservation impact | Inspect local full copies with 0, 1–2 or 3–5 reported seeds. Only error-free, actively seeding transfers with complete metadata, zero remaining bytes and verified bytes covering the entire torrent count. These figures cannot establish uniqueness or causation. |
| Storage forecast | Compare known remaining bytes and pending magnet estimates with the reserve. Click Largest pending to see what is consuming the budget. Unknown sizes suppress the margin. |
| Trends | Switch between 24 hours and 7 days. Each chart uses its own scale. The four series track free bytes, reserve margin, local full seeds with 0–5 reported seeds and snapshot entries with 1–5 seeds. A missing feed leaves gaps. |
| Privacy | Hide names clears the search and displays aliases. For stronger protection launch with `--private` so the browser never receives real names. Lock clears the tab and its session token. Anyone holding the original URL can reopen it until you stop the server. |
| Share report | Preview, copy or download a JSON summary. It includes counts, rounded GiB, snapshot age and reserve warnings. It excludes names, hashes, endpoints, history and credentials. The preview shows the sample time and stays fixed until reopened. A failed refresh closes the preview. Review the numbers before sharing. |

### Keep trend history across restarts

```sh
./seedkeeper dashboard --reserve-gib 100 --feed feed.local.json --private --history-dir ./trends.local
```

While the live dashboard process runs it samples Transmission every 15 minutes, including when the tab is closed. It keeps up to seven days of aggregate readings. The optional history directory stores a single file named `seedkeeper-trends-v1.json`. Use a dedicated private directory for each client and reserve configuration, with one writer. The file contains timestamps and metrics. If startup rejects future samples after a clock change, check the system clock. If it is correct, keep the original history file and start with a new directory. The dashboard repairs backward time jumps during a running session. Demo mode uses synthetic history and never writes this file.

## Live prerequisites

- A reachable Transmission daemon exposing legacy HTTP RPC with `torrent-get`, `session-get` and, for writes, `torrent-add`. Keep the download directory on one filesystem and use a single writer.
- A current, trusted JSON snapshot in the [ATor](https://github.com/Project-ELYX/ATor) row format. Use a regular local file and spell each required JSON key exactly once as shown in the [input contract](AGENTS.md#input-contract). Use material you have permission to redistribute.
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

[MITNC-1.0 license](LICENSE)

## Testing

Run `go test -race -coverprofile=coverage.out ./...` and `go tool cover -func=coverage.out` to inspect Go statement coverage. The integration tests start a loopback dashboard against a simulated Transmission service. They do not require a live seedbox. GitHub Actions also checks the compiled command's exit behavior.

To run the separate browser checks on macOS or Linux, install Chrome and Node.js 22+ and run these commands from the repository root.

```sh
go build -o seedkeeper .
cd tests/browser
npm ci --ignore-scripts
npm test
```

Browser tests cover the demo plus an authenticated dashboard backed by simulated Transmission. They check filtering, mobile layout, privacy, report export, failed refreshes and session locking. Its dependencies are for testing only. Go coverage excludes the browser code. Neither suite demonstrates that an external swarm can deliver a complete copy.
