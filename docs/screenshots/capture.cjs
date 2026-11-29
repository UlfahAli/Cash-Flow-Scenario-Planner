"use strict";

const assert = require("node:assert/strict");
const path = require("node:path");

async function capture() {
  const [baseURL, executablePath, playwrightModule = "playwright-core"] = process.argv.slice(2);
  if (!baseURL || !executablePath) {
    throw new Error("Usage: node docs/screenshots/capture.cjs URL CHROMIUM_PATH [PLAYWRIGHT_MODULE]");
  }
  const { chromium } = require(playwrightModule);
  const browser = await chromium.launch({ executablePath, headless: true });
  try {
    const page = await browser.newPage({ viewport: { width: 1365, height: 960 }, deviceScaleFactor: 1 });
    const errors = [];
    page.on("pageerror", error => errors.push(error.message));
    page.on("console", message => {
      if (message.text().includes("Content Security Policy")) errors.push(message.text());
    });
    const screenshot = async name => {
      await page.screenshot({ path: path.join(__dirname, name + ".png"), fullPage: true, animations: "disabled" });
      console.log("Captured " + name + ".png");
    };
    const charts = async count => {
      await page.waitForFunction(n => {
        const canvases = [...document.querySelectorAll("canvas")];
        return canvases.length === n && canvases.every(canvas => globalThis.Chart?.getChart(canvas));
      }, count);
      await page.evaluate(() => {
        for (const canvas of document.querySelectorAll("canvas")) {
          const chart = globalThis.Chart.getChart(canvas);
          chart.stop();
          chart.update("none");
        }
      });
    };
    await page.goto(baseURL);
    await page.getByRole("heading", { name: "Demo: synthetic data only" }).waitFor();
    await screenshot("landing");
    await page.getByRole("button", { name: "Enter demo" }).click();
    await page.waitForURL("**/dashboard");
    await charts(2);
    await page.getByText("AI summary disabled.", { exact: true }).waitFor();
    await screenshot("dashboard");
    await page.getByRole("link", { name: "Scenarios" }).click();
    await page.locator("select[name=customer]").selectOption({ label: "Ashwick Joinery" });
    await page.getByRole("button", { name: "Run and save scenario" }).click();
    await page.getByRole("heading", { name: "Change from baseline" }).waitFor();
    assert.equal(new URL(page.url()).pathname, "/scenarios");
    assert.match(await page.locator("#scenario-panel").innerText(), /Week 8.*£2,327.77/);
    await charts(2);
    await screenshot("scenario");

    await page.getByRole("link", { name: "Receipts" }).click();
    const csv = "receipt_id,date,amount_pence,currency,counterparty_guess,confidence\n" +
      "synthetic-screenshot-check,2026-12-10,125,GBP,Workshop,0.50\n";
    await page.getByLabel("Receipt CSV").setInputFiles({
      name: "synthetic.csv", mimeType: "text/csv", buffer: Buffer.from(csv),
    });
    await page.getByRole("button", { name: "Import receipts" }).click();
    await page.getByRole("status").getByText("Imported 1 uncertain receipt(s).", { exact: true }).waitFor();
    assert.deepEqual(errors, []);
    console.log("Verified HTMX writes, native CSV form, local charts, and strict CSP.");
  } finally {
    await browser.close();
  }
}

capture().catch(error => {
  console.error(error);
  process.exitCode = 1;
});
