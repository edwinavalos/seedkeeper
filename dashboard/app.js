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
const filters = {
  attention: (r) => r.Issues?.length,
  missing: (r) =>
    r.metadataPercentComplete != null && r.metadataPercentComplete < 1,
  unknown: (r) => r.Pending == null,
  disconnected: (r) => r.Status === 4 && !r.PeersConnected && r.Pending !== 0,
  scarce: (r) => r.Seeds != null && r.Seeds <= 5 && !r.Replica,
  replicas: (r) => r.Replica && r.Seeds != null && r.Seeds <= 5,
  protectedZero: (r) => r.Replica && r.Seeds === 0,
  protectedCritical: (r) => r.Replica && r.Seeds >= 1 && r.Seeds <= 2,
  protectedEndangered: (r) => r.Replica && r.Seeds >= 3 && r.Seeds <= 5,
  pending: (r) => r.Pending > 0,
};
function priority(r) {
  if (r.Error) return 0;
  if (filters.unknown(r)) return 1;
  if (filters.disconnected(r)) return 2;
  if (filters.missing(r)) return 3;
  return filters.scarce(r) ? 4 : 5;
}
function action(id, label) {
  return '<button type="button" data-show="' + id + '">' + label + "</button>";
}
function insights(d) {
  const s = d.Summary;
  const copies = s.Zero.Copies + s.Critical.Copies + s.Endangered.Copies;
  const bytes = s.Zero.Bytes + s.Critical.Bytes + s.Endangered.Bytes;
  const issues = [
    ["Errors", "Client errors", s.Errors],
    ["missing", "Awaiting metadata", s.Metadata],
    ["unknown", "Unknown size", s.Unknown],
    ["disconnected", "No peers", s.Disconnected],
    ["scarce", "Scarce without a full seed", s.Scarce],
  ];
  $("insights").innerHTML =
    `<article class="attention"><div class="line"><h2>Needs attention</h2>${action("attention", "Review " + s.Attention)}</div>
 <div class="actions">${
   issues
     .filter((x) => x[2])
     .map(([id, label, n]) => action(id, n + " · " + label))
     .join("") || "No issues detected"
 }</div>
 <p>Counts can overlap. Peer activity is a current observation.</p></article>
 <article class="impact"><div class="line"><h2>Preservation impact</h2>${d.Snapshot ? action("replicas", "View " + copies) : ""}</div>
 ${
   d.Snapshot
     ? `<b>${fmt(bytes)}</b> across ${copies} verified full ${copies === 1 ? "copy" : "copies"} seeding here
 <div class="actions">${[
   ["protectedZero", "0 seeds", s.Zero],
   ["protectedCritical", "1–2 seeds", s.Critical],
   ["protectedEndangered", "3–5 seeds", s.Endangered],
 ]
   .map(([key, label, x]) =>
     action(key, label + " · " + x.Copies + " / " + fmt(x.Bytes)),
   )
   .join("")}</div>`
     : "<p>Load a recent snapshot to match verified local copies to reported seed counts.</p>"
 }</article>`;
}
document.addEventListener("click", (e) => {
  const key = e.target.closest("[data-show]")?.dataset.show;
  if (!key) return;
  $("filter").value = key;
  $("query").value = "";
  $("sort").value = key === "pending" ? "Pending" : "Priority";
  table();
  document.querySelector(".scroll").scrollTop = 0;
  $("filter").focus({ preventScroll: true });
  document.querySelector(".list").scrollIntoView();
});
let current = null,
  locked = false,
  hidden = sessionStorage.getItem("hidden") === "yes";
function mask() {
  const hide = hidden || current?.Private;
  $("privacy").textContent = hide ? "Show names" : "Hide names";
  $("privacy").setAttribute("aria-pressed", String(Boolean(hide)));
  $("privacy").disabled = Boolean(current?.Private);
  if (current?.Private) $("privacy").textContent = "Names hidden";
  $("query").placeholder = hide ? "Search aliases" : "Search by name";
  table();
}
$("privacy").onclick = () => {
  hidden = !hidden;
  sessionStorage.setItem("hidden", hidden ? "yes" : "no");
  $("query").value = "";
  mask();
};
function displayName(r) {
  return hidden || current?.Private ? r.Alias : r.Name;
}
function render(d) {
  current = d;
  $("share").disabled = false;
  insights(d);
  trends(d);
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
    d.SaveFailed
      ? "History could not be saved. Check directory access and available space."
      : "",
    d.Capacity && !capacity
      ? "Configured capacity is below reported free space. Check --capacity-gib."
      : "",
  ]
    .filter(Boolean)
    .join(" ");
  $("cards").innerHTML =
    `<article><div class="line"><h2>Storage forecast</h2>${action("pending", "Largest pending")}</div>
<div class="line"><b>${fmt(d.Free)} free</b><small>${capacity ? fmt(d.Capacity - d.Free) + " used of " + fmt(d.Capacity) : "Reserve " + fmt(d.Reserve)}</small></div>
${capacity ? '<progress aria-label="Used space" max="' + d.Capacity + '" value="' + (d.Capacity - d.Free) + '"></progress>' : ""}
${grid([
  ["Known remaining", fmt(d.Summary.KnownBytes)],
  ["Estimated · " + d.Summary.Estimates, fmt(d.Summary.EstimatedBytes)],
  ["Reserve", fmt(d.Reserve)],
])}
${Number.isFinite(margin) ? "<p>" + fmt(pending) + " pending · " + fmt(d.Free - pending) + ' projected free</p><p class="' + (margin < 0 ? "warn" : "") + '">' + fmt(Math.abs(margin)) + (margin < 0 ? " below " : " above ") + fmt(d.Reserve) + " reserve if all downloads finish</p>" : "<p>Projection unavailable. " + (d.Summary.Unknown ? d.Summary.Unknown + " missing size estimates." : "Check inventory data.") + "</p>"}</article>
<article><h2>Transmission · ${rows.length} torrents</h2>
${grid(["Seeding", "Downloading", "Queued"].map((s) => [s, byState(s)]))}
<p>↓ ${rate(sum("RateDownload"))}　 ↑ ${rate(sum("RateUpload"))} · ${sum("PeersConnected")} peer connections</p>
<p>${fmt(sum("UploadedEver"))} uploaded by current torrents · ${count((r) => r.Error)} errors</p></article>
${
  d.Snapshot
    ? `<article><h2>On this box</h2>${bands(counts)}<p>${count((r) => risk(r) && r.Replica)} of ${count(risk)} torrents with 1–5 seeds fully replicated here · ${count((r) => r.Seeds == null)} unmatched</p></article>
<article><h2>Snapshot · ${d.Counts.reduce((a, b) => a + b, 0).toLocaleString()} torrents</h2>${bands(d.Counts)}<p>Measured ${new Date(d.Snapshot).toLocaleString()}</p></article>`
    : ""
}`;
  mask();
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
        filters[f]?.(r) ||
        (f === "risk" && r.Seeds > 0 && r.Seeds <= 5) ||
        (f === "zero" && r.Seeds === 0) ||
        (f === "Errors" && r.Error) ||
        (f === "Unmatched" && r.Seeds == null)) &&
      displayName(r).toLowerCase().includes(q),
  );
  a.sort((x, y) =>
    k === "Priority"
      ? priority(x) - priority(y) ||
        (x.Seeds ?? Infinity) - (y.Seeds ?? Infinity)
      : k === "Seeds"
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
    const name = cell(displayName(r));
    const note = document.createElement("small");
    note.textContent = [
      ...(r.Issues || []),
      r.Pending > 0
        ? (r.metadataPercentComplete === 1 ? "" : "~") +
          fmt(r.Pending) +
          " left"
        : "",
      r.Status === 4 ? r.PeersConnected + " peers" : "",
    ]
      .filter(Boolean)
      .join(" · ");
    if (r.Issues?.length) note.className = "warn";
    name.append(note);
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
if (sessionStorage.getItem("session"))
  headers.Authorization = "Bearer " + sessionStorage.getItem("session");
function invalidateReport() {
  $("share").disabled = true;
  $("report").close();
  for (const id of ["preview", "sample", "result"]) $(id).replaceChildren();
}
function lock() {
  $("fleet").replaceChildren();
  $("boxes").hidden = true;
  $("switch").replaceChildren();
  $("heading").textContent = "Seedkeeper";
  locked = true;
  rows = [];
  current = null;
  sessionStorage.removeItem("session");
  delete headers.Authorization;
  $("query").value = "";
  $("state").textContent = "Locked";
  for (const id of ["cards", "insights", "charts", "period"])
    $(id).replaceChildren();
  invalidateReport();
  for (const id of ["privacy", "lock", "refresh"]) $(id).disabled = true;
  table();
  $("notice").textContent = "Reopen the original dashboard link to return.";
}
$("lock").onclick = lock;
$("range").onchange = () => {
  if (current) trends(current);
};
let selected = null,
  generation = 0;
function layout(fleet) {
  $("fleet").hidden = !fleet;
  for (const id of ["insights", "cards", "history", "share", "privacy"])
    $(id).hidden = fleet;
  document.querySelector(".list").hidden = fleet;
}
function navigate(index, push = true) {
  if (locked) return;
  if (push) history.pushState({ index }, "", "/");
  generation++;
  selected = index;
  busy = false;
  rows = [];
  current = null;
  $("query").value = "";
  $("sort").value = "Seeds";
  $("filter").value = "all";
  $("notice").textContent = "";
  for (const id of ["insights", "cards", "charts", "period", "fleet"])
    $(id).replaceChildren();
  invalidateReport();
  table();
  $("boxes").hidden = index == null;
  layout(index == null);
  if (index != null) $("switch").value = String(index);
  $("heading").textContent =
    index == null
      ? "Fleet overview"
      : $("switch").selectedOptions[0].textContent;
  $("state").textContent = "Connecting…";
  window.scrollTo(0, 0);
  load();
}
$("back").onclick = () => navigate(null);
$("switch").onchange = () => navigate(Number($("switch").value));
window.addEventListener("popstate", (e) => {
  const i = e.state?.index;
  navigate(Number.isInteger(i) && $("switch").options[i] ? i : null, false);
});
function renderFleet(d) {
  layout(true);
  $("heading").textContent = "Fleet overview";
  $("mode").textContent = d.Demo ? "Synthetic demo" : "Read only";
  const live = d.Boxes.filter((b) => b.Online);
  $("state").textContent = live.length
    ? "Oldest sample " +
      new Date(Math.min(...live.map((b) => Date.parse(b.Updated)))).toLocaleTimeString()
    : "No boxes available";
  const sum = (k) => live.reduce((a, b) => a + b[k], 0);
  const below = live.filter((b) => b.Margin != null && b.Margin < 0).length;
  const unknown = live.filter((b) => b.Margin == null).length;
  const unavailable = d.Boxes.length - live.length;
  const group = $("fleet");
  $("switch").replaceChildren(...d.Boxes.map((b, i) => new Option(b.ID, i)));
  group.innerHTML = `<section><article><h2>Connected · ${live.length} of ${d.Boxes.length} boxes</h2>
 ${grid([
   ["Free space", live.length ? fmt(sum("Free")) : "—"],
   ["Download", rate(sum("Down"))],
   ["Upload", rate(sum("Up"))],
 ])}
 <p>${below} below reserve · ${unknown} unknown forecasts · ${unavailable} unavailable</p></article>
 <article><h2>Coverage · ${sum("Torrents")} entries</h2>
 ${grid([
   ["Unique torrents", d.UniqueTorrents],
   ["Unique full seeds", d.UniqueFullSeeds],
   ["Full copies", sum("FullSeeds")],
 ])}
 <p>${sum("Seeding")} seeding · ${sum("Attention")} needing attention</p></article></section>
 <div class="line"><h2>Seedboxes</h2><small>Totals include responding boxes only. Reserves are per box.</small></div>
 <div class="boxgrid"></div>`;
  const cards = group.querySelector(".boxgrid");
  for (const [i, b] of d.Boxes.entries()) {
    const tile = document.createElement("article");
    tile.className = "box";
    const margin =
      b.Margin == null
        ? "Forecast unavailable"
        : fmt(Math.abs(b.Margin)) +
          (b.Margin < 0 ? " below reserve" : " above reserve");
    tile.innerHTML = `<div class="line"><h2></h2><small class="${b.Online ? "" : "warn"}">${b.Online ? "● Connected" : "Unavailable"}</small></div>
 ${
   b.Online
     ? `<b>${fmt(b.Free)} free</b>
 ${b.Capacity >= b.Free && b.Capacity > 0 ? '<progress aria-label="Used space" max="' + b.Capacity + '" value="' + (b.Capacity - b.Free) + '"></progress>' : ""}
 <p class="${b.Margin < 0 ? "warn" : ""}">${margin}</p>
 ${grid([
   ["Torrents", b.Torrents],
   ["Seeding", b.Seeding],
   ["Attention", b.Attention],
 ])}
 <p>↓ ${rate(b.Down)}　↑ ${rate(b.Up)}</p>
 <p>${b.Snapshot ? b.Matched + " of " + b.Torrents + " matched" : "No recent snapshot"}${b.SaveFailed ? " · History write failed" : ""}</p>`
     : "<p>Check connectivity and credentials. Other boxes are unaffected.</p>"
 }
 <button>Open dashboard →</button>`;
    tile.querySelector("h2").textContent = b.ID;
    const open = tile.querySelector("button");
    open.setAttribute("aria-label", "Open " + b.ID);
    open.onclick = () => navigate(i);
    cards.append(tile);
  }
  $("notice").textContent = "";
}
async function load() {
  if (busy || locked) return;
  const request = generation;
  busy = true;
  $("refresh").disabled = true;
  try {
    const res = await fetch(
      selected == null ? "/stats" : "/stats?box=" + selected,
      { headers },
    );
    if (request !== generation) return;
    if (res.status === 403) {
      lock();
      return;
    }
    if (!res.ok) throw Error();
    const d = await res.json();
    if (!locked && request === generation) {
      if (d.Boxes) renderFleet(d);
      else {
        layout(false);
        render(d);
      }
    }
  } catch {
    if (locked || request !== generation) return;
    invalidateReport();
    $("notice").textContent =
      "Refresh failed. Check Transmission connectivity and credentials. Previous readings may be stale.";
  } finally {
    if (request === generation) {
      busy = false;
      $("refresh").disabled = locked;
    }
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

// Keep the time axis proportional. Never connect observations across an outage.
function trends(d) {
  const hours = Number($("range").value);
  const end = Date.parse(d.Updated),
    start = end - hours * 3600000;
  const points = d.History.filter((v) => Date.parse(v.At) >= start);
  const charts = $("charts");
  charts.replaceChildren();
  for (const [k, title, format] of [
    ["Free", "Free space", fmt],
    ["Margin", "Reserve margin", fmt],
    ["Copies", "Full seeds · 0–5", String],
    ["Scarce", "Snapshot · 1–5", String],
  ]) {
    const box = document.createElement("div");
    const values = points.map((v) => v[k]).filter(Number.isFinite);
    const small = document.createElement("small");
    small.textContent = title;
    const last = document.createElement("b");
    last.textContent =
      points.at(-1)?.[k] == null ? "—" : format(points.at(-1)[k]);
    const change = document.createElement("small");
    const diff = values.at(-1) - values[0];
    change.textContent =
      points.at(-1)?.[k] == null
        ? "No current reading"
        : values.length < 2
          ? "Waiting for samples"
          : (diff > 0 ? "+" : "") + format(diff) + " since first reading";
    box.append(small, last);
    const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    svg.setAttribute("viewBox", "0 0 240 48");
    svg.setAttribute("aria-hidden", "true");
    const min = Math.min(...values),
      max = Math.max(...values);
    let path = "",
      previous = 0;
    for (const v of points) {
      if (!Number.isFinite(v[k])) {
        previous = 0;
        continue;
      }
      const time = Date.parse(v.At);
      const x = 3 + (234 * (time - start)) / (end - start);
      const y = min === max ? 24 : 44 - (40 * (v[k] - min)) / (max - min);
      path +=
        (time - previous > 29 * 60000 ? "M" : "L") + x + " " + y + "l0.01 0";
      previous = time;
    }
    const line = document.createElementNS(svg.namespaceURI, "path");
    line.setAttribute("d", path);
    svg.append(line);
    box.append(svg, change);
    charts.append(box);
  }
  $("period").textContent =
    (d.Demo ? "Synthetic history" : "15-minute samples") +
    " · " +
    points.length +
    " readings · Gaps indicate missing data";
}

// Deliberately enumerate aggregate fields. Never serialize rows or session state.
function report(d) {
  const s = d.Summary;
  const round = (n) => (n == null ? null : Math.round(n / 1024 ** 3));
  const copies = s.Zero.Copies + s.Critical.Copies + s.Endangered.Copies;
  const bytes = s.Zero.Bytes + s.Critical.Bytes + s.Endangered.Bytes;
  return {
    version: 1,
    demo: d.Demo,
    snapshot_age_hours: d.Snapshot
      ? Math.floor((Date.now() - Date.parse(d.Snapshot)) / 3600000)
      : null,
    torrents: d.Rows.length,
    seeding: d.Rows.filter((t) => t.Status === 6).length,
    needs_attention: s.Attention,
    errors: s.Errors,
    unknown_sizes: s.Unknown,
    full_seeds_0_to_5: d.Snapshot ? copies : null,
    full_seed_gib_0_to_5: d.Snapshot ? round(bytes) : null,
    free_gib: round(d.Free),
    pending_gib: d.Margin == null ? null : round(d.Free - d.Margin - d.Reserve),
    reserve_margin_gib: round(d.Margin),
    below_reserve: d.Margin == null ? null : d.Margin < 0,
  };
}
$("share").onclick = () => {
  if (!current || $("share").disabled) return;
  $("sample").textContent =
    "Frozen sample from " +
    new Date(current.Updated).toLocaleString() +
    ". Reopen this report for the latest reading.";
  $("preview").textContent = JSON.stringify(report(current), null, 2);
  $("result").textContent = "";
  $("report").showModal();
};
$("close").onclick = () => $("report").close();
$("copy").onclick = async () => {
  if (!$("report").open || $("share").disabled) return;
  try {
    await navigator.clipboard.writeText($("preview").textContent);
    $("result").textContent = "Copied";
  } catch {
    $("result").textContent = "Select the preview to copy manually.";
  }
};
$("download").onclick = () => {
  if (!$("report").open || $("share").disabled) return;
  const a = document.createElement("a");
  a.href = URL.createObjectURL(
    new Blob([$("preview").textContent], { type: "application/json" }),
  );
  a.download = "seedkeeper-report.json";
  a.click();
  setTimeout(() => URL.revokeObjectURL(a.href), 1000);
};
