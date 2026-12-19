const { test } = require("node:test");
const assert = require("node:assert/strict");
const { chromium } = require("playwright-core");
const { spawn } = require("node:child_process");
const { readFile } = require("node:fs/promises");
const path = require("node:path");
const { once } = require("node:events");

test(
  "demo dashboard, privacy and report handoff",
  { timeout: 90000 },
  async (t) => {
    const server = spawn(path.resolve(__dirname, "../../seedkeeper"), [
      "dashboard",
      "--demo",
      "--port",
      "0",
    ]);
    t.after(() => server.kill());
    const [line] = await once(server.stdout, "data");
    const url = line.toString().trim();
    assert.match(url, /^http:\/\/127\.0\.0\.1:\d+\/$/);
    const browser = await chromium.launch({
      channel: "chrome",
      headless: true,
    });
    t.after(() => browser.close());
    const page = await browser.newPage();
    const errors = [];
    page.on("pageerror", (e) => errors.push(e.message));
    page.setDefaultTimeout(5000);
    await page.goto(url);
    const rows = page.locator("tbody tr");
    await rows.first().waitFor();
    assert.equal(await rows.count(), 12);
    for (const [filter, count] of Object.entries({
      attention: 5,
      missing: 1,
      disconnected: 1,
      Errors: 1,
      scarce: 4,
      replicas: 3,
      pending: 5,
    })) {
      await page.click('[data-show="' + filter + '"]');
      assert.equal(await rows.count(), count, filter);
    }
    assert.match(await rows.first().textContent(), /Lunar atlas/);
    await page.selectOption("#range", "168");
    assert.equal(await page.locator("#charts svg path").count(), 4);
    await page.selectOption("#filter", "all");
    await page.fill("#query", "maps");
    assert.equal(await rows.count(), 1);
    await page.click("#privacy");
    assert.equal(await page.inputValue("#query"), "");
    assert.equal(await rows.count(), 12);
    assert.doesNotMatch(await page.textContent("body"), /Public domain maps/);
    await page.click("#share");
    const report = JSON.parse(await page.textContent("#preview"));
    assert.equal(report.full_seeds_0_to_5, 3);
    assert.equal(report.needs_attention, 5);
    // Reject new fields until someone reviews their privacy implications.
    assert.deepEqual(
      Object.keys(report).sort(),
      [
        "version",
        "demo",
        "snapshot_age_hours",
        "torrents",
        "seeding",
        "needs_attention",
        "errors",
        "unknown_sizes",
        "full_seeds_0_to_5",
        "full_seed_gib_0_to_5",
        "free_gib",
        "pending_gib",
        "reserve_margin_gib",
        "below_reserve",
      ].sort(),
    );
    assert.ok(
      Object.values(report).every(
        (v) => typeof v === "number" || typeof v === "boolean",
      ),
    );
    const [download] = await Promise.all([
      page.waitForEvent("download"),
      page.click("#download"),
    ]);
    assert.deepEqual(
      JSON.parse(await readFile(await download.path(), "utf8")),
      report,
    );
    await page.click("#close");
    await page.click("#privacy");
    for (const width of [320, 390, 768, 1280]) {
      await page.setViewportSize({ width, height: 900 });
      assert.equal(
        await page.evaluate(() => document.documentElement.scrollWidth),
        width,
      );
    }
    // Lock must also discard a refresh that was already in flight.
    let release;
    const gate = new Promise((resolve) => {
      release = resolve;
    });
    await page.route("**/stats", async (route) => {
      await gate;
      await route.continue();
    });
    const request = page.waitForRequest("**/stats");
    await page.click("#refresh");
    await request;
    await page.click("#lock");
    release();
    await page.waitForFunction(() => !busy);
    assert.equal(await page.textContent("#state"), "Locked");
    assert.doesNotMatch(await page.textContent("body"), /Public domain maps/);
    assert.equal(await page.textContent("#preview"), "");
    assert.deepEqual(errors, []);
  },
);

test(
  "authenticated private dashboard and stale report recovery",
  { timeout: 90000 },
  async (t) => {
    const { createServer } = require("node:http");
    const methods = [];
    const rpc = createServer(async (req, res) => {
      let data = "";
      for await (const chunk of req) data += chunk;
      const { method } = JSON.parse(data);
      methods.push(method);
      const args =
        method === "session-get"
          ? { "download-dir-free-space": 3 * 1024 ** 3 }
          : {
              torrents: [
                {
                  name: "sensitive-name",
                  hashString: "a".repeat(40),
                  metadataPercentComplete: 0,
                  leftUntilDone: 0,
                  status: 4,
                  seeds: 1,
                  estimate: 512,
                },
              ],
            };
      res.end(JSON.stringify({ result: "success", arguments: args }));
    });
    rpc.listen(0, "127.0.0.1");
    await once(rpc, "listening");
    t.after(() => rpc.close());
    const server = spawn(
      path.resolve(__dirname, "../../seedkeeper"),
      ["dashboard", "--private", "--port", "0", "--reserve-gib", "1"],
      {
        env: {
          ...process.env,
          SEEDKEEPER_RPC: "http://127.0.0.1:" + rpc.address().port,
          SEEDKEEPER_PASSWORD: "synthetic",
          SEEDKEEPER_USER: "",
        },
      },
    );
    t.after(() => server.kill());
    const [line] = await once(server.stdout, "data");
    const link = new URL(line.toString().trim());
    assert.ok(link.hash.length > 1);
    const browser = await chromium.launch({
      channel: "chrome",
      headless: true,
    });
    t.after(() => browser.close());
    const page = await browser.newPage();
    page.setDefaultTimeout(8000);
    const first = page.waitForResponse("**/stats");
    await page.goto(link.href);
    const stats = await (await first).json();
    assert.doesNotMatch(JSON.stringify(stats), /sensitive-name|a{40}/);
    assert.equal(stats.Rows[0].Seeds, null);
    assert.equal(stats.Margin, null);
    await page.waitForSelector("tbody tr");
    assert.equal(new URL(page.url()).hash, "");
    assert.equal(await page.isDisabled("#privacy"), true);
    await page.reload();
    await page.waitForSelector("tbody tr");
    assert.match(await page.textContent("tbody"), /Torrent [A-F0-9]+/);
    await page.click("#share");
    assert.equal(
      JSON.parse(await page.textContent("#preview")).below_reserve,
      null,
    );
    await page.route("**/stats", (route) => route.fulfill({ status: 502 }), {
      times: 1,
    });
    // Simulate the scheduled refresh while the modal prevents manual clicks.
    await page.evaluate(() =>
      document.dispatchEvent(new Event("visibilitychange")),
    );
    await page.waitForFunction(() =>
      document.querySelector("#notice").textContent.includes("Refresh failed"),
    );
    assert.equal(await page.isVisible("#report"), false);
    assert.equal(await page.textContent("#preview"), "");
    assert.equal(await page.isDisabled("#share"), true);
    await page.click("#refresh");
    await page.click("#share");
    assert.ok(await page.textContent("#sample"));
    await page.click("#close");
    await page.click("#lock");
    const denied = page.waitForResponse("**/stats");
    await page.reload();
    assert.equal((await denied).status(), 403);
    await page.waitForFunction(
      () => document.querySelector("#state").textContent === "Locked",
    );
    assert.doesNotMatch(await page.textContent("body"), /Torrent [A-F0-9]{8}/);
    assert.deepEqual([...new Set(methods)].sort(), [
      "session-get",
      "torrent-get",
    ]);
  },
);

test(
  "fleet overview, drilldown, switching and browser back",
  { timeout: 90000 },
  async (t) => {
    const server = spawn(path.resolve(__dirname, "../../seedkeeper"), [
      "dashboard",
      "--demo-fleet",
      "--port",
      "0",
    ]);
    t.after(() => server.kill());
    const [line] = await once(server.stdout, "data");
    const browser = await chromium.launch({
      channel: "chrome",
      headless: true,
    });
    t.after(() => browser.close());
    const page = await browser.newPage({
      viewport: { width: 1280, height: 800 },
    });
    page.setDefaultTimeout(6000);
    const errors = [];
    page.on("pageerror", (err) => errors.push(err.message));
    await page.goto(line.toString().trim());
    await page.waitForSelector(".box");
    assert.equal(await page.locator(".box").count(), 3);
    assert.match(await page.textContent("#fleet"), /12 of 12 matched/);
    assert.match(await page.textContent("#state"), /Oldest sample/);
    assert.match(await page.textContent("#fleet"), /28 entries/);
    assert.equal(await page.locator("tbody tr").count(), 0);
    await page.getByRole("button", { name: "Open cedar" }).click();
    await page.waitForSelector("tbody td[data-label]");
    assert.equal(await page.locator("tbody tr").count(), 12);
    await page.fill("#query", "maps");
    await page.selectOption("#switch", "1");
    await page.waitForSelector("tbody td[data-label]");
    assert.equal(await page.inputValue("#query"), "");
    assert.equal(await page.locator("tbody tr").count(), 8);
    assert.equal(await page.textContent("#heading"), "harbor");
    await page.goBack();
    await page.waitForSelector("tbody td[data-label]");
    assert.equal(await page.textContent("#heading"), "cedar");
    await page.click("#back");
    await page.waitForSelector(".box");
    assert.doesNotMatch(await page.textContent("body"), /Public domain maps/);
    await page.setViewportSize({ width: 360, height: 820 });
    assert.equal(
      await page.evaluate(() => document.documentElement.scrollWidth),
      360,
    );
    await page.click("#lock");
    assert.doesNotMatch(await page.textContent("body"), /cedar/);
    assert.deepEqual(errors, []);
  },
);
