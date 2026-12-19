"use strict";
const $ = (id) => document.getElementById(id);
const fmt = (n) => {
  if (n == null || !Number.isFinite(n)) return "—";
  if (n < 0) return "−" + fmt(-n);
  const i = Math.min(4, Math.floor(Math.log2(Math.max(1, n)) / 10));
  return (
    (n / 1024 ** i).toLocaleString(undefined, {
      maximumFractionDigits: i === 4 ? 2 : 1,
    }) +
    " " +
    ["B", "KiB", "MiB", "GiB", "TiB"][i]
  );
};
const rate = (n) => (n ? fmt(n) + "/s" : "—");
const grid = (items) =>
  '<div class="metrics grid ' +
  (items.length === 4 ? "four" : "") +
  '">' +
  items
    .map(
      ([label, value]) =>
        "<div><small>" +
        label +
        "</small><b>" +
        value.toLocaleString() +
        "</b></div>",
    )
    .join("") +
  "</div>";
const states = [
  "Paused",
  "Checking",
  "Checking",
  "Queued",
  "Downloading",
  "Queued",
  "Seeding",
];
let rows = [],
  busy = false;
function render(d) {
  rows = d.Rows.map((r) => ({ ...r, state: states[r.Status] || "Unknown" }));
  const sum = (k) => rows.reduce((a, r) => a + r[k], 0);
  const count = (fn) => rows.filter(fn).length;
  const byState = (s) => count((r) => r.state === s);
  const risk = (r) => r.Seeds >= 1 && r.Seeds <= 5;
  const margin = d.Margin ?? NaN;
  const pending = d.Free - d.Reserve - margin;
  const capacity = d.Capacity >= d.Free && d.Capacity > 0;
  const labels = ["Zero", "Critical · 1–2", "At risk · 3–5", "Healthy · 6+"];
  const counts = [
    count((r) => r.Seeds === 0),
    count((r) => r.Seeds >= 1 && r.Seeds <= 2),
    count((r) => r.Seeds >= 3 && r.Seeds <= 5),
    count((r) => r.Seeds > 5),
  ];
  const bands = (values) => grid(labels.map((k, i) => [k, values[i]]));
  $("mode").textContent = d.Demo ? "Synthetic demo" : "Read only";
  $("state").textContent =
    "Updated " + new Date(d.Updated).toLocaleTimeString();
  $("notice").textContent = [
    !d.Snapshot
      ? "Snapshot unavailable. Supply a valid --feed file from the last 18 hours for seed counts."
      : "",
    d.Capacity && !capacity
      ? "Configured capacity is below reported free space. Check --capacity-gib."
      : "",
  ]
    .filter(Boolean)
    .join(" ");
  $("cards").innerHTML = `<article><h2>Disk space</h2>
<div class="line"><b>${fmt(d.Free)} free</b><small>${capacity ? fmt(d.Capacity - d.Free) + " used of " + fmt(d.Capacity) : "Reserve " + fmt(d.Reserve)}</small></div>
${capacity ? '<progress aria-label="Used space" max="' + d.Capacity + '" value="' + (d.Capacity - d.Free) + '"></progress>' : ""}
${Number.isFinite(margin) ? "<p>" + fmt(pending) + " pending · " + fmt(d.Free - pending) + ' projected free</p><p class="' + (margin < 0 ? "warn" : "") + '">' + fmt(Math.abs(margin)) + (margin < 0 ? " below " : " above ") + fmt(d.Reserve) + " reserve if all downloads finish</p>" : "<p>Projection unavailable. Check inventory and pending magnet sizes.</p>"}</article>
<article><h2>Transmission · ${rows.length} torrents</h2>
${grid(["Seeding", "Downloading", "Queued"].map((s) => [s, byState(s)]))}
<p>↓ ${rate(sum("RateDownload"))}　 ↑ ${rate(sum("RateUpload"))} · ${sum("PeersConnected")} peer connections</p>
<p>${fmt(sum("UploadedEver"))} uploaded by current torrents · ${count((r) => r.Error)} errors</p></article>
${
  d.Snapshot
    ? `<article><h2>On this box</h2>${bands(counts)}<p>${count((r) => risk(r) && r.Status === 6)} of ${count(risk)} torrents with 1–5 seeds seeding here · ${count((r) => r.Seeds == null)} unmatched</p></article>
<article><h2>Snapshot · ${d.Counts.reduce((a, b) => a + b, 0).toLocaleString()} torrents</h2>${bands(d.Counts)}<p>Measured ${new Date(d.Snapshot).toLocaleString()}</p></article>`
    : ""
}`;
  table();
}
const labels = [...document.querySelectorAll("th")].map((th) => th.textContent);
function table() {
  const f = $("filter").value,
    q = $("query").value.toLowerCase(),
    k = $("sort").value;
  const a = rows.filter(
    (r) =>
      (f === "all" ||
        f === r.state ||
        (f === "risk" && r.Seeds > 0 && r.Seeds <= 5) ||
        (f === "zero" && r.Seeds === 0) ||
        (f === "Errors" && r.Error) ||
        (f === "Unmatched" && r.Seeds == null)) &&
      r.Name.toLowerCase().includes(q),
  );
  a.sort((x, y) =>
    k === "Seeds"
      ? (x.Seeds ?? Infinity) - (y.Seeds ?? Infinity) ||
        y.PercentDone - x.PercentDone
      : k === "TotalSize"
        ? (y.TotalSize || y.Estimate) - (x.TotalSize || x.Estimate)
        : y[k] - x[k],
  );
  $("count").textContent = "Torrents · " + a.length;
  const body = document.createDocumentFragment();
  for (const r of a) {
    const tr = document.createElement("tr");
    const cell = (value, cls = "") => {
      const td = tr.insertCell();
      td.dataset.label = labels[td.cellIndex];
      td.textContent = value;
      td.className = cls;
      return td;
    };
    cell(r.Name);
    cell(r.Seeds ?? "—", r.Seeds != null && r.Seeds <= 2 ? "warn" : "");
    cell(r.Error ? "Error" : r.state, r.Error ? "warn" : "");
    const done = r.metadataPercentComplete === 1;
    const td = cell(done ? (100 * r.PercentDone).toFixed(1) + "%" : "Metadata");
    if (done) {
      const p = document.createElement("progress");
      p.value = r.PercentDone;
      p.setAttribute("aria-label", "Completion");
      td.append(p);
    }
    cell(
      r.TotalSize ? fmt(r.TotalSize) : r.Estimate ? "~" + fmt(r.Estimate) : "—",
    );
    cell(rate(r.RateDownload));
    cell(rate(r.RateUpload));
    cell(fmt(r.UploadedEver));
    body.append(tr);
  }
  $("body").replaceChildren(body);
  if (!a.length) {
    const td = $("body").insertRow().insertCell();
    td.colSpan = 8;
    td.textContent = "No matching torrents";
  }
}
const headers = { "X-Panel": "1" };
if (location.hash) {
  sessionStorage.setItem("session", location.hash.slice(1));
  history.replaceState(null, "", "/");
}
const token = sessionStorage.getItem("session");
if (token) headers.Authorization = "Bearer " + token;
async function load() {
  if (busy) return;
  busy = true;
  $("refresh").disabled = true;
  try {
    const res = await fetch("/stats", { headers });
    if (res.status === 403) {
      rows = [];
      sessionStorage.removeItem("session");
      delete headers.Authorization;
      $("query").value = "";
      $("state").textContent = "Disconnected";
      $("cards").replaceChildren();
      table();
      $("notice").textContent =
        "Reopen the private link printed by the running dashboard.";
      return;
    }
    if (!res.ok) throw Error();
    render(await res.json());
  } catch {
    $("notice").textContent =
      "Refresh failed. Check Transmission connectivity and credentials. Previous readings may be stale.";
  } finally {
    busy = false;
    $("refresh").disabled = false;
  }
}
$("refresh").onclick = load;
$("filter").onchange = $("sort").onchange = $("query").oninput = table;
document.addEventListener("visibilitychange", () => {
  if (!document.hidden) load();
});
load();
setInterval(() => {
  if (!document.hidden) load();
}, 30000);
