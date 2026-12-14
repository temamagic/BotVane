"use strict";

const BotHistory = (() => {
  const get = id => document.getElementById(id);
  const rows = get("history-rows");
  const list = get("history-list");
  const result = get("history-result");
  const compare = get("history-compare");
  const status = get("history-status");
  const dates = new Intl.DateTimeFormat("ru-RU", {
    year: "numeric", month: "2-digit", day: "2-digit", hour: "2-digit",
    minute: "2-digit", second: "2-digit", fractionalSecondDigits: 3,
  });
  let scenario = "";
  let pending;
  let baseline = "";
  let current = "";

  function clearResult() {
    pending?.abort();
    result.replaceChildren();
    result.hidden = true;
  }

  function showStatus(text = "", failed = false) {
    status.textContent = text;
    status.className = failed ? "notice error" : "notice";
  }

  async function load(route, params, render) {
    clearResult();
    const controller = new AbortController();
    pending = controller;
    showStatus("Загрузка…");
    try {
      const query = new URLSearchParams({scenario, ...params});
      const response = await fetch(route + "?" + query, {signal: controller.signal});
      const data = await response.json();
      if (controller.signal.aborted) return;
      if (!response.ok) throw new Error(data.error || "Не удалось открыть историю.");
      showStatus();
      render(data);
    } catch (error) {
      if (!controller.signal.aborted) showStatus(error.message, true);
    }
  }

  function choose(role, file, label) {
    const input = document.createElement("input");
    input.type = "radio";
    input.name = "history-" + role;
    input.value = file;
    input.checked = (role === "baseline" ? baseline : current) === file;
    input.setAttribute("aria-label", (role === "baseline" ? "Базовый" : "Текущий") + " прогон " + label);
    input.addEventListener("change", () => {
      if (role === "baseline") baseline = file;
      else current = file;
      clearResult();
      compare.disabled = !baseline || !current || baseline === current;
      showStatus(baseline === current ? "Выберите два разных прогона." : "");
    });
    const control = element("label", "history-choice");
    control.append(input, element("span", "", role === "baseline" ? "Базовый" : "Текущий"));
    return control;
  }

  function showResult() {
    result.hidden = false;
    result.focus({preventScroll: true});
    result.scrollIntoView({block: "nearest"});
  }

  function renderList({enabled, runs}) {
    if (!runs.length) {
      showStatus(enabled ? "Для этого сценария пока нет сохранённых прогонов." : "Сохранение отчётов отключено.");
      return;
    }
    const files = runs.map(run => run.file);
    if (!files.includes(current)) current = files[0];
    if (!files.includes(baseline)) baseline = files.find(file => file !== current) || "";
    list.hidden = false;
    for (const run of runs) {
      const row = rows.insertRow();
      const date = dates.format(new Date(run.date));
      const time = element("time", "", date);
      time.dateTime = run.date;
      time.title = run.file;
      row.insertCell().append(time);
      const badge = element("span");
      setBadge(badge, run.status);
      row.insertCell().append(badge);
      for (const role of ["baseline", "current"]) {
        row.insertCell().append(choose(role, run.file, date));
      }
      const open = element("button", "button secondary", "Открыть");
      open.type = "button";
      open.setAttribute("aria-label", "Открыть отчёт " + date);
      open.addEventListener("click", () => load("/api/history/run", {file: run.file}, (report) => {
        const steps = element("ol", "manual-steps report-steps");
        drawRunSteps(steps, report, { done: true, showBotResponses: true });
        result.append(element("h3", "", "Прогон " + date + apiSummary(report)));
        if (steps.childElementCount) result.append(steps);
        else result.append(element("pre", "narrative", report.narrative));
        showResult();
      }));
      row.insertCell().append(open);
    }
    compare.disabled = !baseline || !current || baseline === current;
    if (runs.length === 1) showStatus("Сравнение будет доступно после второго прогона.");
  }

  function open(name, keepPair = false) {
    clearResult();
    if (!keepPair || scenario !== name) baseline = current = "";
    scenario = name;
    list.hidden = true;
    compare.disabled = true;
    rows.replaceChildren();
    if (!scenario) {
      showStatus("Укажите в YAML поле name, чтобы открыть историю сценария.");
      return;
    }
    return load("/api/history", {}, renderList);
  }

  get("history-refresh").addEventListener("click", () => open(scenario, true));
  compare.addEventListener("click", () => load("/api/history/compare", {baseline, current}, data => {
    const title = data.regression ? "Обнаружена регрессия" : "Новых регрессий нет";
    result.append(element("h3", "", title));
    for (const [label, error] of [["Базовый", data.baseline_error], ["Текущий", data.current_error]]) {
      if (error) result.append(element("p", "notice", label + " прогон — " + error));
    }
    for (const step of data.steps) {
      const details = element("details", "step");
      details.open = step.regression;
      details.classList.toggle("regression", step.regression);
      details.append(element("summary", "", step.heading), element("pre", "narrative", step.evidence));
      result.append(details);
    }
    showResult();
  }));

  return {open, close: clearResult};
})();
