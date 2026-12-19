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
