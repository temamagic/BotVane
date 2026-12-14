// Run from scripts/e2e.sh against its disposable demo and copied scenarios.
const { chromium } = require("playwright");
const path = require("node:path");
const fs = require("node:fs");
const assert = require("node:assert/strict");

async function capture(origin, dir) {
  assert.equal(new URL(origin).hostname, "127.0.0.1");
  fs.mkdirSync(dir, {recursive: true});
  const browser = await chromium.launch({channel: process.env.BOTVANE_BROWSER_CHANNEL || undefined});
  try {
    const page = await browser.newPage({viewport: {width: 1490, height: 920}, deviceScaleFactor: 1});
    page.setDefaultTimeout(10000);
    const snap = async name => {
      await page.mouse.move(5, 5);
      await page.screenshot({path: path.join(dir, name + ".png"), animations:"disabled"});
    };
    await page.goto(origin);
    await page.locator('button[data-file="coffee-order.yaml"]').click();
    await page.locator("#run-manual").click();
    for (let i=1;i<=7;i++) {
      await page.locator("#manual-next").click();
      await page.locator('#manual-steps[data-result-count="' + i + '"]').waitFor();
    }
    await page.locator("#chat-panel").getByText("✅ Подтвердить", {exact:true}).waitFor();
    await snap("steps");
    await page.locator("#manual-remaining").click();
    await page.locator("#report-heading").waitFor();
    await page.locator("#chat-panel").getByText("Заказ принят", {exact:false}).first().waitFor();
    await page.locator("#mode-code").click();
    await snap("editor");
  } finally {
    await browser.close();
  }
}
capture(process.argv[2],process.argv[3]).catch(e => { console.error(e);process.exitCode=1; });
