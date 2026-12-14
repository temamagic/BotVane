"use strict";

const byId = (id) => document.getElementById(id);
const yaml = byId("yaml");
const filename = byId("filename");
const fileList = byId("file-list");
const statusLine = byId("editor-status");
const controls = {
  new: byId("new"),
  save: byId("save"),
  validate: byId("validate"),
  run: byId("run"),
  manual: byId("run-manual"),
  suite: byId("run-suite"),
};
const starter = [
  "schema_version: 2",
  "name: Запуск бота",
  "steps:",
  "  - id: start",
  "    type: send_message",
  "    text: /start",
  "  - id: greeting",
  "    type: wait_call",
  "    method: sendMessage",
  "",
].join("\n");

let selected = null;
let revision = null;
let saved = "";
let editing = false;
let busy = false;
let manual = null;
let lastReport = null;
let suiteAvailable = false;
let manualInFlight = false;
let manualStopRequested = false;
let mode = "editor";
let view = "edit";
let formError = "";
let scenarioChat = "";
let chatTimer;
let reportTextURL;
const reload = byId("reload-scenario");
const builder = window.ScenarioBuilder;
const chat = window.BotChat;

// A textarea normalizes line endings on assignment. Keep the original text
// until the code view is actually edited.
let codeText = "";
let codeView = "";
let builderReady = false;

function writeCode(source) {
  yaml.value = source;
  codeView = yaml.value;
  codeText = source;
}

function codeSource() {
  return yaml.value === codeView ? codeText : yaml.value;
}

function readSource() {
  return mode === "editor" ? builder.source() : codeSource();
}

function selectChat(force = false) {
  clearTimeout(chatTimer);
  const id = mode === "editor" ? builder.chatID() : builder.chatIDFromSource(yaml.value);
  if (id && (force || id !== scenarioChat)) {
    scenarioChat = id;
    chat.open(id);
  }
}

function showMode(next, nextView = "edit") {
  mode = next;
  if (view === "history" && nextView !== view) BotHistory.close();
  view = nextView;
  byId("builder-fields").hidden = view !== "edit" || mode !== "editor";
  yaml.hidden = view !== "edit" || mode !== "code";
  byId("code-keys").hidden = yaml.hidden;
  byId("scenario-narrative").hidden = view !== "plan";
  byId("history").hidden = view !== "history";
  byId("mode-editor").setAttribute("aria-pressed", String(view === "edit" && mode === "editor"));
  byId("mode-code").setAttribute("aria-pressed", String(view === "edit" && mode === "code"));
  byId("mode-describe").setAttribute("aria-pressed", String(view === "plan"));
  byId("mode-history").setAttribute("aria-pressed", String(view === "history"));
}

function switchMode(next) {
  if (busy || (mode === next && view === "edit")) return;
  if (mode === next) {
    showMode(next);
    notice();
    return;
  }
  try {
    if (next === "code") {
      writeCode(builder.source());
    } else if (!builderReady || codeSource() !== builder.source()) {
      builder.load(codeSource());
      builder.render();
      builderReady = true;
    }
    formError = "";
    showMode(next);
    selectChat();
    notice();
  } catch (error) {
    notice(error.message, "error");
  }
  syncControls();
}

byId("mode-editor").addEventListener("click", () => switchMode("editor"));
byId("mode-code").addEventListener("click", () => switchMode("code"));
byId("mode-describe").addEventListener("click", () => {
  if (view === "plan") return;
  perform("Готовим план сценария…", async () => {
    const { narrative } = await request("/api/describe", "POST", readSource());
    const plan = byId("scenario-narrative");
    plan.textContent = narrative;
    showMode(mode, "plan");
    plan.focus();
    notice();
  });
});

byId("mode-history").addEventListener("click", () => {
  const name = builder.nameFromSource(codeSource());
  showMode(mode, "history");
  BotHistory.open(name);
  notice();
});

function scenarioPath(name) {
  return "/api/scenarios?" + new URLSearchParams({ name });
}

async function request(path, method = "GET", content, currentRevision) {
  const options = { method, headers: {} };
  if (content !== undefined) {
    options.headers["Content-Type"] = "application/json";
    options.body = JSON.stringify({ content });
  }
  if (currentRevision) options.headers["If-Match"] = currentRevision;
  const response = await fetch(path, options);
  if (!response.ok) {
    const body = await response.json().catch(() => ({}));
    const error = new Error(body.error || `Ошибка запроса (${response.status})`);
    error.status = response.status;
    throw error;
  }
  if (response.status === 204 || response.status === 201) {
    return { revision: response.headers.get("ETag") };
  }
  return response.json();
}

function notice(message = "", kind = "") {
  statusLine.textContent = message;
  statusLine.className = "notice" + (kind ? " " + kind : "");
}

function dirty() {
  return editing && (selected === null || formError !== "" || codeSource() !== saved);
}

function canLeave() {
  return !dirty() || window.confirm("Сбросить несохранённые изменения?");
}

function syncControls() {
  byId("empty").hidden = editing;
  byId("document").hidden = !editing;
  byId("name-row").hidden = selected !== null;
  const current = byId("current-file");
  current.hidden = !editing;
  current.textContent = (selected || "Новый сценарий") + (dirty() ? " · Не сохранён" : "");

  const locked = busy || manual !== null;
  controls.manual.disabled = locked || !editing;
  controls.suite.disabled = locked || !fileList.childElementCount;
  byId("manual-next").disabled = busy || manual === null;
  byId("manual-remaining").disabled = busy || manual === null;
  byId("manual-stop").disabled = manual === null || manualStopRequested || (busy && !manualInFlight);
  controls.new.disabled = locked;
  controls.save.disabled = locked || !dirty() || (selected === null && !filename.value.trim());
  controls.validate.disabled = locked || !editing;
  controls.run.disabled = locked || !editing;
  reload.disabled = locked;
  filename.readOnly = locked;
  yaml.readOnly = locked;
  byId("builder-fields").disabled = locked;
  byId("mode-editor").disabled = locked;
  byId("mode-code").disabled = locked;
  byId("mode-describe").disabled = locked;
  byId("mode-history").disabled = locked;

  for (const button of fileList.querySelectorAll("button")) {
    button.disabled = locked;
    if (button.dataset.file === selected) {
      button.setAttribute("aria-current", "true");
    } else {
      button.removeAttribute("aria-current");
    }
  }
}

async function perform(message, action) {
  if (busy) {
    return;
  }
  busy = true;
  syncControls();
  notice(message);
  try {
    await action();
  } catch (error) {
    notice(error.message, "error");
  } finally {
    busy = false;
    syncControls();
  }
}

const fileSearch = byId("file-search");
let filesStatus = "";

function filterFiles() {
  const query = fileSearch.value.trim().toLocaleLowerCase();
  let visible = 0;
  for (const row of fileList.children) {
    row.hidden = !Array.from(row.firstChild.children, part => part.textContent).join(" ").toLocaleLowerCase().includes(query);
    if (!row.hidden) visible++;
  }
  const status = byId("file-list-status");
  status.textContent = filesStatus || (visible ? "" : "Сценарии не найдены.");
  status.hidden = !status.textContent;
}

fileSearch.addEventListener("input", filterFiles);

async function refreshFiles() {
  const status = byId("file-list-status");
  status.textContent = "Загружаем файлы…";
  status.hidden = false;
  try {
    const { files, metadata = {} } = await request("/api/scenarios");
    const scrollTop = fileList.scrollTop;
    fileList.replaceChildren();
    for (const name of files) {
      const row = element("li");
      const { name: title, description } = metadata[name] || {};
      const button = element("button", "file-button");
      button.append(element("span", title ? "file-name" : "file-filename", title || name));
      if (title) button.append(element("span", "file-filename", name));
      if (description) button.append(element("span", "file-description", description));
      button.type = "button";
      button.dataset.file = name;
      button.dataset.title = title || name;
      button.addEventListener("click", () => openFile(name));
      row.append(button);
      fileList.append(row);
    }
    filesStatus = files.length ? "" : "Пока нет сценариев.";
    filterFiles();
    fileList.scrollTop = scrollTop;
  } catch (error) {
    filesStatus = error.message;
    filterFiles();
  }
  syncControls();
  return fileList.querySelector("button")?.dataset.file;
}

function edit(name, content, currentRevision = null) {
  byId("manual-run").hidden = true;
  selected = name;
  revision = currentRevision;
  writeCode(content);
  saved = content;
  filename.value = "";
  editing = true;
  formError = "";
  reload.hidden = true;
  notice();
  builderReady = false;
  try {
    builder.load(content);
    builder.render();
    builderReady = true;
    showMode("editor");
  } catch (error) {
    showMode("code");
    notice(error.message, "error");
  }
  selectChat(true);
  showResults(null);
  syncControls();
}

function openFile(name, reopen = false) {
  if ((!reopen && selected === name) || !canLeave()) {
    return;
  }
  perform("Открываем сценарий…", async () => {
    const { content, revision } = await request(scenarioPath(name));
    edit(name, content, revision);
  });
}

controls.new.addEventListener("click", () => {
  if (!canLeave()) {
    return;
  }
  edit(null, starter);
  notice();
  filename.focus();
});

reload.addEventListener("click", () => openFile(selected, true));

controls.save.addEventListener("click", () => {
  const creating = selected === null;
  const name = creating ? filename.value.trim() : selected;
  perform("Сохраняем сценарий…", async () => {
    const content = readSource();
    try {
      const savedFile = await request(scenarioPath(name), creating ? "POST" : "PUT", content, revision);
      revision = savedFile.revision;
    } catch (error) {
      if (error.status === 412) reload.hidden = false;
      throw error;
    }
    selected = name;
    saved = content;
    reload.hidden = true;
    await refreshFiles();
    notice("Сценарий сохранён.", "ok");
  });
});

controls.validate.addEventListener("click", () => {
  perform("Проверяем YAML…", async () => {
    await request("/api/validate", "POST", readSource());
    notice("Сценарий прошёл проверку YAML.", "ok");
  });
});

function showResults(kind) {
  byId("results-nav").hidden = !lastReport && !suiteAvailable;
  byId("results-single").disabled = !lastReport;
  byId("results-suite").disabled = !suiteAvailable;
  byId("results-single").setAttribute("aria-pressed", String(kind === "single"));
  byId("results-suite").setAttribute("aria-pressed", String(kind === "suite"));
  byId("report").hidden = kind !== "single" || !lastReport;
  byId("suite-report").hidden = kind !== "suite" || !suiteAvailable;
}

byId("results-single").addEventListener("click", () => showResults("single"));
byId("results-suite").addEventListener("click", () => showResults("suite"));

controls.run.addEventListener("click", () => {
  byId("manual-run").hidden = true;
  showResults(null);
  perform("Выполняем сценарий…", async () => {
    const source = readSource();
    selectChat(true);
    chat.setBusy(true);
    try {
      const report = await request("/api/run", "POST", source);
      renderReport(report);
      if (view === "history") BotHistory.open(report.name);
      notice("Выполнение завершено.");
      byId("report").scrollIntoView({block: "nearest"});
    } finally {
      chat.setBusy(false);
      chat.refresh();
    }
  });
});

const suiteRows = new Map();

function drawSuiteEntry(entry) {
  const row = suiteRows.get(entry.file);
  const title = entry.name || row.dataset.title;
  const details = element("div", "suite-result-details");
  details.append(element("strong", "suite-result-name", title));
  if (title !== entry.file) details.append(element("div", "file-filename", entry.file));

  if (entry.step_number) {
    details.append(element("p", "suite-step", `Шаг ${entry.step_number} · ${entry.step}`));
    if (entry.action) details.append(element("p", "muted", entry.action));
  }
  if (entry.report?.strict_api) {
    row.dataset.apiFailures = String(entry.report.steps.reduce((n, step) => n + (step.api_failures?.length || 0), 0));
    if (Number(row.dataset.apiFailures)) details.append(element("p", "suite-step", "Отказов Bot API · " + row.dataset.apiFailures));
  }
  if (entry.error) details.append(element("p", "notice error", entry.error));
  if (entry.artifact_error) details.append(element("p", "muted", entry.artifact_error));

  const status = element("span");
  setBadge(status, entry.status);
  const trailing = element("div", "suite-result-trailing");
  trailing.append(status);
  if (entry.artifact_url) {
    const link = element("a", "", "Отчёт JSON");
    link.href = entry.artifact_url;
    link.download = "";
    trailing.append(link);
  }
  row.dataset.status = entry.status;
  row.replaceChildren(details, trailing);
  if (entry.report?.plan?.length || entry.report?.steps?.length) {
    const expand = element("details", "suite-step-details");
    const steps = element("ol", "manual-steps report-steps");
    steps.setAttribute("aria-label", "Шаги сценария " + title);
    expand.append(element("summary", "", "Шаги сценария"), steps);
    expand.addEventListener("toggle", () => {
      if (expand.open && !steps.childElementCount) drawRunSteps(steps, {
        ...entry.report, step_evidence: entry.step_evidence,
      }, { done: true });
    });
    row.append(expand);
  }
}

function showSuiteStatus(done) {
  const statuses = Array.from(suiteRows.values(), row => row.dataset.status);
  const passed = statuses.filter(status => status === "passed").length;
  const failed = statuses.filter(status => status === "failed").length;
  const errors = statuses.filter(status => status === "error").length;
  const unknown = statuses.filter(status => !["queued", "running", "passed", "failed", "error"].includes(status)).length;
  const finished = passed + failed + errors + unknown;
  const prefix = done ? "Готово" : `Готово ${finished} из ${statuses.length}`;
  const strictRows = Array.from(suiteRows.values()).filter(row => row.dataset.apiFailures !== undefined);
  const api = strictRows.length ? " · Отказов Bot API " + strictRows.reduce((n, row) => n + Number(row.dataset.apiFailures), 0) : "";
  byId("suite-status").textContent = `${prefix} · Прошли ${passed} · Не прошли ${failed} · Ошибки ${errors + unknown}${api}`;
}

async function readSuite() {
  const response = await fetch("/api/suite", { method: "POST" });
  if (!response.ok) {
    const body = await response.json().catch(() => ({}));
    throw new Error(body.error || `Ошибка запроса (${response.status})`);
  }
  const reader = response.body.pipeThrough(new TextDecoderStream()).getReader();
  const names = new Map(Array.from(fileList.querySelectorAll("button"), button => [button.dataset.file, button.dataset.title]));
  let buffer = "", complete = false;
  try {
    while (!complete) {
      const { value, done } = await reader.read();
      if (done) break;
      buffer += value;
      const lines = buffer.split("\n");
      buffer = lines.pop();
      for (const line of lines) {
        const event = JSON.parse(line);
        if (event.error) throw new Error(event.error);
        if (event.files) {
          const list = byId("suite-results");
          for (const file of event.files) {
            const row = element("li", "suite-result");
            row.dataset.file = file;
            row.dataset.title = names.get(file) || file;
            suiteRows.set(file, row);
            drawSuiteEntry({ file, status: "queued" });
            list.append(row);
          }
          showSuiteStatus(false);
        } else if (event.entry) {
          drawSuiteEntry(event.entry);
          showSuiteStatus(false);
          chat.refresh();
        } else if (event.done) {
          complete = true;
          showSuiteStatus(true);
        }
      }
    }
  } finally {
    if (!complete) await reader.cancel().catch(() => {});
    reader.releaseLock();
  }
  if (!complete) throw new Error("Связь с прогоном прервалась.");
}

controls.suite.addEventListener("click", () => {
  perform("Выполняем сохранённые сценарии…", async () => {
    byId("manual-run").hidden = true;
    showResults(null);
    byId("suite-results").replaceChildren();
    byId("suite-status").textContent = "Загружаем список сценариев…";
    suiteAvailable = true;
    showResults("suite");
    byId("suite-title").focus();
    suiteRows.clear();
    chat.setBusy(true);
    try {
      await readSuite();
      notice("Все сценарии обработаны.");
    } catch (error) {
      byId("suite-status").textContent = error.message;
      const current = byId("suite-results").querySelector('[data-status="running"]');
      if (current) drawSuiteEntry({ file: current.dataset.file, status: "interrupted" });
      throw error;
    } finally {
      chat.setBusy(false);
      chat.refresh();
    }
  });
});

const stepStates = {
  pending: "Ожидает", next: "Следующий", running: "Выполняется",
  passed: "Пройден", failed: "Не пройден", error: "Ошибка", not_run: "Не запускался",
};

const stepIcons = { passed: "✓", failed: "×", error: "×", not_run: "–", pending: "·", next: "›", running: "•" };

function apiSummary(report) {
  if (!report?.strict_api) return "";
  const count = (report.steps || []).reduce((total, step) => total + (step.api_failures?.length || 0), 0);
  return " · Строгая проверка Bot API · отказов " + count;
}

function drawRunSteps(list, report, { active = -1, executing = false, done = false, showBotResponses = false } = {}) {
  const results = report.steps || [];
  const plan = report.plan?.length ? report.plan : results;
  const open = new Set(Array.from(list.querySelectorAll("details[open]"), node => node.dataset.stepIndex));
  list.replaceChildren(...plan.map((step, index) => {
    const result = results[index];
    const current = index === active;
    const status = result?.status || (current ? (executing ? "running" : "next") : done ? "not_run" : "pending");
    const row = element("li", "manual-step");
    row.dataset.status = status;
    if (current) row.setAttribute("aria-current", "step");

    const heading = element(result ? "summary" : "div", "run-step-heading");
    const icon = element("span", "run-step-icon", stepIcons[status] || stepIcons.pending);
    icon.setAttribute("aria-hidden", "true");
    heading.append(icon, element("span", "run-step-name", `${index + 1}. ${step.id}`),
      element("span", "manual-step-status", stepStates[status] || status));

    if (result) {
      const detail = element("details", "run-step");
      detail.dataset.stepIndex = String(index);
      detail.open = open.has(String(index)) ||
        (index >= Number(list.dataset.resultCount || 0) && (status === "failed" || status === "error"));
      detail.append(heading, renderStepDetails(result, report.step_evidence?.[index]));
      row.append(detail);
      if (showBotResponses && result.type === "wait_call") {
        const preview = BotChat.renderRecordedResponse(result.call);
        if (preview) {
          const response = element("div", "history-bot-response");
          response.append(preview);
          row.append(response);
        }
      }
    } else {
      row.append(heading);
      if (current) {
        row.append(element("p", "manual-step-action", step.action));
        if (step.description) row.append(element("p", "muted manual-step-description", step.description));
      }
    }
    return row;
  }));
  list.dataset.resultCount = String(results.length);
}

function showManualProgress(result, executing = false) {
  const list = byId("manual-steps");
  const count = result.steps.length;
  const active = count;
  drawRunSteps(list, result, { active, executing });

  const progress = byId("manual-progress");
  progress.textContent = `Шаг ${count + 1} из ${result.plan.length}`;
  byId("manual-run").hidden = false;

  // Keep the active step visible without moving the editor or the chat.
  const row = list.children[active];
  if (row) {
    const top = row.offsetTop, bottom = top + row.offsetHeight;
    if (top < list.scrollTop || row.offsetHeight >= list.clientHeight) list.scrollTop = top;
    else if (bottom > list.scrollTop + list.clientHeight) list.scrollTop = bottom - list.clientHeight;
  }
}

function showManualResult(result) {
  manual = result.done ? null : result;
  chat.setBusy(Boolean(manual));
  chat.refresh();
  if (result.done) {
    byId("manual-run").hidden = true;
    renderReport(result);
    byId("report-heading").focus();
  } else {
    showManualProgress(result);
  }
  syncControls();
}

controls.manual.addEventListener("click", () => {
  byId("manual-run").hidden = true;
  showResults(null);
  perform("Подготавливаем пошаговый запуск…", async () => {
    const result = await request("/api/step-run", "POST", readSource());
    selectChat(true);
    byId("manual-steps").replaceChildren();
    byId("manual-steps").dataset.resultCount = "0";
    showManualResult(result);
    notice();
  }).then(() => { if (manual) byId("manual-next").focus(); });
});

function advanceManualRun(remaining) {
  if (!manual || busy) return;
  manualInFlight = true;
  const focusID = remaining ? "manual-remaining" : "manual-next";
  perform(remaining ? "Выполняем оставшиеся шаги…" : "Выполняем шаг…", async () => {
    try {
      do {
        showManualProgress(manual, true);
        const result = await request(`/api/step-run/${manual.id}/${manual.steps.length}`, "POST");
        showManualResult(result);
      } while (remaining && manual && !manualStopRequested);

      if (manual && manualStopRequested) {
        await stopManualRun();
      } else {
        notice(manual ? "" : "Выполнение завершено.");
      }
    } catch (error) {
      if (error.status === 404) endManualRun();
      else if (manual) showManualProgress(manual);
      throw error;
    } finally {
      manualInFlight = false;
      manualStopRequested = false;
    }
  }).then(() => {
    if (manual) byId(focusID).focus();
  });
}

byId("manual-next").addEventListener("click", () => advanceManualRun(false));
byId("manual-remaining").addEventListener("click", () => advanceManualRun(true));

function endManualRun() {
  renderReport({ ...manual, status: "interrupted" });
  byId("manual-run").hidden = true;
  manual = null;
  chat.setBusy(false);
  byId("report-heading").focus();
}

async function stopManualRun() {
  await request(`/api/step-run/${manual.id}/stop`, "POST");
  endManualRun();
  notice("Пошаговый запуск остановлен.");
}

byId("manual-stop").addEventListener("click", () => {
  if (!manual) return;
  if (manualInFlight) {
    manualStopRequested = true;
    notice("Остановка после текущего шага…");
    syncControls();
    return;
  }
  perform("Останавливаем запуск…", stopManualRun);
});

window.addEventListener("pagehide", () => {
  if (manual) fetch(`/api/step-run/${manual.id}/stop`, { method: "POST", keepalive: true }).catch(() => {});
});

function element(tag, className = "", value = "") {
  const node = document.createElement(tag);
  node.className = className;
  node.textContent = value;
  return node;
}

const statusLabel = new Map([
  ["passed", "Пройдено"],
  ["running", "Выполняется"],
  ["queued", "Ожидает"],
  ["interrupted", "Прервано"],
  ["failed", "Не пройдено"],
  ["error", "Ошибка"],
]);

function setBadge(node, status) {
  node.textContent = statusLabel.get(status) || status;
  node.className = "badge";
  if (statusLabel.has(status)) {
    node.classList.add(status);
  }
}

function evidenceField(label, value) {
  const field = element("div");
  const text = element("pre", "", value);
  text.tabIndex = 0;
  text.setAttribute("aria-label", label);
  field.append(element("p", "evidence-label", label), text);
  return field;
}

function renderStepDetails(step, values = {}) {
  const body = element("div", "step-body");
  if (step.action) body.append(element("p", "", step.action));
  if (step.description) body.append(element("p", "muted", step.description));
  if (step.error) {
    body.append(element("p", "notice error", step.error));
  }
  for (const call of step.api_failures || []) {
    const message = call.params?.text || call.params?.caption;
    if (message) body.append(evidenceField("Отклонено · " + call.method, message));
  }
  const evidence = element("div", "evidence");
  if (Object.hasOwn(values, "expected")) {
    evidence.append(evidenceField("Ожидалось", values.expected));
  }
  if (step.observation_missing) {
    evidence.append(evidenceField("Получено", "нет наблюдения"));
  } else if (Object.hasOwn(values, "actual")) {
    evidence.append(evidenceField("Получено", values.actual));
  }
  body.append(evidence);

  const raw = element("details", "raw");
  const json = element("pre", "", values.raw || JSON.stringify(step, null, 2));
  json.tabIndex = 0;
  json.setAttribute("aria-label", "Данные шага (JSON)");
  raw.append(element("summary", "", "Данные шага (JSON)"), json);
  body.append(raw);

  return body;
}

function renderReport(report) {
  byId("report-heading").textContent = (report.name || "Результат запуска") + apiSummary(report);
  setBadge(byId("report-status"), report.status);
  byId("report-narrative").textContent = report.narrative;
  byId("report-artifact").hidden = !report.artifact_path;
  byId("report-path").textContent = report.artifact_path || "";
  const error = byId("report-save-error");
  error.textContent = report.artifact_error || "";
  error.hidden = !report.artifact_error;
  const download = byId("report-download");
  download.hidden = !report.artifact_url;
  if (report.artifact_url) download.href = report.artifact_url;
  else download.removeAttribute("href");
  if (reportTextURL) URL.revokeObjectURL(reportTextURL);
  reportTextURL = URL.createObjectURL(new Blob([report.narrative], { type: "text/plain;charset=utf-8" }));
  const textDownload = byId("report-download-text");
  textDownload.href = reportTextURL;
  const reportFilename = report.artifact_path?.split(/[\\/]/).pop() || "botvane-report.json";
  textDownload.download = reportFilename.replace(/\.json$/, ".txt");
  const errorLine = byId("report-error");
  errorLine.textContent = report.error || "";
  errorLine.hidden = !report.error || report.steps?.some(step => step.status === "failed" || step.status === "error");
  const list = byId("step-list");
  list.replaceChildren();
  list.dataset.resultCount = "0";
  drawRunSteps(list, report, { done: true });
  lastReport = report;
  showResults("single");
}

function updateDocumentState() {
  notice();
  syncControls();
}

byId("builder").addEventListener("builderchange", () => {
  try {
    writeCode(builder.source());
    formError = "";
  } catch (error) {
    formError = error.message;
  }
  notice();
  syncControls();
  clearTimeout(chatTimer);
  chatTimer = setTimeout(selectChat, 400);
});
yaml.addEventListener("input", () => {
  updateDocumentState();
  clearTimeout(chatTimer);
  chatTimer = setTimeout(selectChat, 500);
});
filename.addEventListener("input", updateDocumentState);

document.addEventListener("keydown", (event) => {
  if (editing && (event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "s") {
    event.preventDefault();
    controls.save.click();
  }
});
window.addEventListener("beforeunload", (event) => {
  if (dirty()) {
    event.preventDefault();
    event.returnValue = "";
  }
});

refreshFiles().then((firstFile) => {
  if (firstFile && !editing) {
    const requested = new URLSearchParams(location.search).get("file");
    const exists = [...fileList.querySelectorAll("button")].some(row => row.dataset.file === requested);
    openFile(exists ? requested : firstFile);
  }
});
