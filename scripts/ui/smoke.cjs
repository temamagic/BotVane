// scripts/e2e.sh starts the disposable GUI, tgfake and synthetic bot.
const assert = require("node:assert/strict");
const { chromium } = require("playwright");

async function smoke(origin) {
  const browser = await chromium.launch({ channel: process.env.BOTVANE_BROWSER_CHANNEL || undefined });
  try {
    const context = await browser.newContext();
    const errors = [];
    context.on("weberror", event => errors.push(event.error().message));
    async function openEditor() {
      const page = await context.newPage();
      await page.goto(origin);
      await page.locator('button[data-file="parameter-echo.yaml"]').click();
      await page.locator("#mode-code").click();
      return page;
    }
    const first = await openEditor();
    const second = await openEditor();
    const yaml = second.locator("#yaml");
    const content = await yaml.inputValue();
    const committed = content + "\n# CI first tab\n";
    const draft = content + "\n# CI second tab\n";

    async function save(page, expected) {
      const response = page.waitForResponse(r => r.url().includes("/api/scenarios?") && r.request().method() === "PUT");
      await page.locator("#save").click();
      assert.equal((await response).status(), expected);
    }
    await first.locator("#yaml").fill(committed);
    await save(first, 204);
    await yaml.fill(draft);
    await save(second, 412);
    assert.equal(await yaml.inputValue(), draft);
    await second.locator("#reload-scenario").waitFor();
    second.once("dialog", dialog => dialog.accept());
    await second.locator("#reload-scenario").click();
    await second.locator("#mode-code").click();
    assert.equal(await yaml.inputValue(), committed);

    await yaml.focus();
    await yaml.evaluate(el => el.setSelectionRange(0, 0));
    await yaml.press("Tab");
    assert.equal(await yaml.inputValue(), "  " + committed);
    await yaml.press("Shift+Tab");
    assert.equal(await yaml.inputValue(), committed);

    async function run(status) {
      const response = second.waitForResponse(r => r.url().endsWith("/api/run"));
      await second.locator("#run").click();
      const result = await (await response).json();
      assert.equal(result.status, status);
      assert.ok(result.artifact_url);
    }
    await run("passed");
    const wrong = committed.replace('prefix: "Эхо: "', 'prefix: "Ошибка: "');
    assert.notEqual(wrong, committed);
    await yaml.fill(wrong);
    await run("failed");
    await second.locator("#mode-history").click();
    await second.locator("#history-compare").click();
    const regression = second.locator("#history-result details.regression[open]");
    await regression.waitFor();
    const evidence = await regression.innerText();
    for (const fragment of ["check-label", 'Ожидалось — "Ошибка: заказ №42"', 'Получено — "Эхо: заказ №42"']) {
      assert.ok(evidence.includes(fragment), evidence);
    }
    await second.setViewportSize({width: 375, height: 812});
    assert.ok(await second.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth));
    const widths = await second.locator(".history-scroll").evaluate(el => [el.scrollWidth, el.clientWidth]);
    assert.ok(widths[0] <= widths[1], "All history controls fit the mobile viewport");
    assert.deepEqual(errors, []);
    console.log("Browser E2E passed (concurrent saves, draft recovery, indentation, run history, regression evidence, mobile layout)");
  } finally {
    await browser.close();
  }
}

smoke(process.argv[2]).catch(error => {
  console.error(error);
  process.exitCode = 1;
});
