// Drives the fleet-live page in headless Chromium and records what it shows.
//
//   node capture.js live  <url> <outdir>   wait for devices, sample twice, screenshot each
//   node capture.js stale <url> <outdir>   wait for the staleness banner, screenshot it
//
// Requires Playwright (`require('playwright')`). Prints one JSON object per run.
const fs = require("fs");
const path = require("path");
const { chromium } = require("playwright");

async function readPage(page) {
  return page.evaluate(() => {
    const text = (sel) => document.querySelector(sel)?.textContent.trim().replace(/\s+/g, " ") ?? null;
    const rows = [...document.querySelectorAll("tbody tr[id^='device-']")].map((tr) => ({
      id: tr.id,
      cls: tr.className,
      cells: [...tr.querySelectorAll("td")].map((td) => td.textContent.trim().replace(/\s+/g, " ")),
    }));
    return {
      banner: text("#stale-banner"),
      devicesOnline: text("#devices-online"),
      errorRate: text("#error-rate"),
      ingestRate: text("#ingest-rate"),
      rows,
    };
  });
}

(async () => {
  const [mode, url, outdir] = process.argv.slice(2);
  fs.mkdirSync(outdir, { recursive: true });
  const browser = await chromium.launch({ headless: true });
  const page = await browser.newPage({ viewport: { width: 1000, height: 720 } });
  const result = { mode, url, samples: [] };

  await page.goto(url, { waitUntil: "domcontentloaded" });
  await page.waitForSelector("tbody tr[id^='device-']", { timeout: 30000 });

  if (mode === "live") {
    for (const name of ["live-1", "live-2"]) {
      await page.waitForTimeout(3000);
      await page.screenshot({ path: path.join(outdir, `${name}.png`), fullPage: true });
      result.samples.push({ shot: `${name}.png`, ...(await readPage(page)) });
    }
  } else if (mode === "stale") {
    await page.waitForSelector("#stale-banner", { timeout: 60000 });
    await page.waitForTimeout(1500);
    await page.screenshot({ path: path.join(outdir, "stale.png"), fullPage: true });
    result.samples.push({ shot: "stale.png", ...(await readPage(page)) });
  } else {
    throw new Error(`unknown mode ${mode}`);
  }

  await browser.close();
  console.log(JSON.stringify(result, null, 2));
})().catch((err) => {
  console.error(err);
  process.exit(1);
});
