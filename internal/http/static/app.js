"use strict";

const gbp = new Intl.NumberFormat("en-GB", { style: "currency", currency: "GBP" });

function renderCharts() {
  for (const canvas of document.querySelectorAll("canvas[data-cash], canvas[data-receipts]")) {
    if (Chart.getChart(canvas)) continue;
    const cash = canvas.hasAttribute("data-cash");
    const points = JSON.parse(cash ? canvas.dataset.cash : canvas.dataset.receipts);
    const firstNegative = points.findIndex(point => point.P10 < 0);
    const lines = [
      ["P10", "#ad3e33"],
      ["P50", "#17665b"],
      ["P90", "#3151a1"],
    ];
    const datasets = cash ? lines.map(([label, color]) => ({
      label, data: points.map(point => point[label] / 100), borderColor: color,
      backgroundColor: color,
      pointRadius: points.map((_, index) => label === "P10" && index === firstNegative ? 7 : 2),
    })) : [{
      label: "Uncertain, weighted", data: points.map(point => point.Uncertain / 100),
      backgroundColor: "#90632d",
    }];
    new Chart(canvas, {
      type: cash ? "line" : "bar",
      data: { labels: points.map(point => "W" + point.Week), datasets },
      options: {
        maintainAspectRatio: false,
        scales: { y: { ticks: { callback: value => gbp.format(value) } } },
        plugins: { tooltip: { callbacks: {
          label: context => context.dataset.label + ": " + gbp.format(context.parsed.y),
        } } },
      },
    });
  }
}

function updateScenarioForm(form) {
  const type = form.querySelector("[data-scenario-type]").value;
  for (const label of form.querySelectorAll("[data-types]")) {
    const enabled = label.dataset.types.split(" ").includes(type);
    label.hidden = !enabled;
    const field = label.querySelector("select, input");
    field.disabled = !enabled;
    if (field.name === "days") field.max = type === "delay_bill" ? 60 : 90;
  }
}
document.addEventListener("DOMContentLoaded", () => {
  renderCharts();
  for (const form of document.querySelectorAll(".scenario-form")) {
    updateScenarioForm(form);
    form.addEventListener("change", event => {
      if (event.target.matches("[data-scenario-type]")) updateScenarioForm(form);
    });
  }
});
document.addEventListener("htmx:beforeSwap", event => {
  if (event.detail.xhr.status === 422) {
    event.detail.shouldSwap = true;
    event.detail.isError = false;
  }
});
document.addEventListener("htmx:beforeCleanupElement", event => {
  if (event.detail.elt.matches("canvas")) Chart.getChart(event.detail.elt)?.destroy();
});
document.addEventListener("htmx:afterSwap", renderCharts);
