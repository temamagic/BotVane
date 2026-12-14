'use strict';

const $ = id => document.getElementById(id);
const el = (tag, text, cls) => {
  const item = document.createElement(tag);
  if (text !== undefined) item.textContent = text;
  if (cls) item.className = cls;
  return item;
};
const option = (text, value) => new Option(text, value);
const pct = ([hit, total]) => total ? (100 * hit / total).toFixed(1) + '%' : '—';
const fraction = pair => pair.join(' / ');
const tabs = document.querySelectorAll('[data-tab]');
let runs = [], current, previous, timer, generation = 0, tab = 'handlers', limit = 60;
const store = new Map();

async function fetchReport(id = '') {
  if (store.has(id)) return store.get(id);
  const response = await fetch('/api/coverage?id=' + encodeURIComponent(id));
  const result = await response.json();
  if (!response.ok) throw new Error(result.error);
  if (id) {
    if (store.size >= 5) store.delete(store.keys().next().value);
    store.set(id, result);
  }
  return result;
}

function section(path) {
  const parts = path.split('/');
  parts.pop();
  return parts.slice(0, 4).join('/') || 'Корень';
}
function selectedFiles(data) {
  return data.files.filter(f => !$('area').value || section(f.path) === $('area').value);
}
function totals(files) {
  const result = {lines:[0,0], branches:[0,0], handlers:[0,0], functions:[0,0]};
  for (const f of files) {
    for (const key of ['lines','branches']) f[key].forEach((n, i) => result[key][i] += n);
    for (const fn of f.functions) {
      const hit = Number(fn.tests.length > 0);
      result.functions[0] += hit;
      result.functions[1]++;
      if (fn.handler) {
        result.handlers[0] += hit;
        result.handlers[1]++;
      }
    }
  }
  return result;
}
function metrics() {
  const now = totals(selectedFiles(current));
  const then = previous && totals(selectedFiles(previous));
  $('metrics').replaceChildren();
  for (const [key,label] of Object.entries({handlers:'Обработчики', functions:'Функции', lines:'Строки', branches:'Ветки'})) {
    const pair = now[key];
    const card = el('div', undefined, 'panel metric');
    const heading = el('div', label, 'metric-title');
    if (then && then[key][1] && pair[1]) {
      const change = 100 * (pair[0] / pair[1] - then[key][0] / then[key][1]);
      const digits = change && Math.abs(change) < 0.05 ? 3 : 1;
      heading.append(el('span', (change > 0 ? '+' : '') + change.toFixed(digits) + ' п.п.', change < 0 ? 'bad' : 'good'));
    }
    const bar = el('progress');
    bar.max = pair[1] || 1;
    bar.value = pair[0];
    bar.setAttribute('aria-label', label);
    card.append(heading, el('strong', pct(pair)), el('span', fraction(pair), 'muted'), bar);
    $('metrics').append(card);
  }
}

function allRows(files) {
  return files.flatMap(file => tab === 'files' ?
    [{file, key:file.path, hit:file.lines[0] > 0}] :
    file.functions.filter(fn => tab !== 'handlers' || fn.handler).map(fn =>
      ({file, fn, key:file.path + '#' + fn.name, hit:fn.tests.length > 0})));
}

function caseLink(index) {
  const c = current.cases[index];
  const text = c.name + (c.file ? ' · ' + c.file : '');
  const link = el(c.file ? 'a' : 'span', text);
  if (c.file) link.href = '/?file=' + encodeURIComponent(c.file);
  const row = el('div');
  row.append(link, el('span', ' · ' + c.status, c.status === 'passed' ? 'good' : 'bad'));
  return row;
}
function detailFor({fn,file}) {
  const body = el('div', undefined, 'detail');
  if (fn) {
    if (fn.tests.length) body.append(...fn.tests.map(caseLink));
    else body.append(el('p', 'Ни один сценарий не выполнил тело функции.'));
  } else {
    body.append(el('code','Пропущенные строки · ' + (file.missing.join(', ') || 'нет')));
    const edges = file.edges.map(([a,b]) => a + ' → ' + (b < 0 ? 'выход' : b));
    body.append(el('code','Непройденные ветки · ' + (edges.join(', ') || 'нет')));
    for (const func of file.functions) {
      const line = el('div');
      line.append(el('code',func.name + ' · ' + func.line, func.tests.length ? 'good' : 'bad'));
      line.append(...func.tests.map(caseLink));
      body.append(line);
    }
  }
  return body;
}

function renderRows() {
  const before = new Map(previous ? allRows(previous.files).map(row => [row.key,row]) : []);
  const filter = $('filter').value;
  const query = $('find').value.trim().toLowerCase();
  const matches = allRows(selectedFiles(current)).filter(row => {
    const old = before.get(row.key);
    if (filter === 'missed' && row.hit || filter === 'hit' && !row.hit ||
        filter === 'new' && (old || row.hit) || filter === 'lost' && (!old?.hit || row.hit) ||
        filter === 'gaps' && !row.file.edges.length) return false;
    if (!query || row.key.toLowerCase().includes(query)) return true;
    return (row.fn ? [row.fn] : row.file.functions).some(fn =>
      fn.name.toLowerCase().includes(query) || fn.tests.some(i => {
        const c = current.cases[i];
        return (c.file + ' ' + c.name).toLowerCase().includes(query);
      }));
  });
  const rows = $('rows');
  rows.replaceChildren();
  $('count').textContent = matches.length ? 'Показано ' + Math.min(limit,matches.length) + ' из ' + matches.length : 'Совпадений нет';
  for (const row of matches.slice(0,limit)) {
    const {file,fn,hit,key} = row;
    const details = el('details');
    const summary = el('summary');
    const title = el('span', fn ? fn.name : file.path, 'title');
    if (fn) title.append(el('small', file.path + ':' + fn.line));
    summary.append(title);
    if (previous && !hit && !before.has(key)) summary.append(el('span','Новый код','bad'));
    if (!hit && before.get(key)?.hit) summary.append(el('span','Ранее выполнялся','bad'));
    if (fn) summary.append(el('span', hit ? 'Сценариев · ' + fn.tests.length : 'Нет вызовов', hit ? 'tag' : 'tag bad'));
    else {
      summary.append(el('span','Строки · ' + fraction(file.lines), 'muted'));
      summary.append(el('span','Ветки · ' + fraction(file.branches), file.edges.length ? 'tag bad' : 'tag'));
    }
    details.append(summary);
    details.addEventListener('toggle', () => {
      if (details.open && details.children.length === 1) details.append(detailFor(row));
    });
    rows.append(details);
  }
  $('more').hidden = limit >= matches.length;
}
function filters() {
  const value = $('filter').value;
  const options = {all:'Все', missed:'Без покрытия', hit:'С покрытием'};
  if (tab === 'files') options.gaps = 'Есть непройденные ветки';
  if (previous) Object.assign(options,{new:'Новые без покрытия',lost:'Потеряли покрытие'});
  $('filter').replaceChildren(...Object.entries(options).map(([v,k]) => option(k,v)));
  $('filter').value = options[value] ? value : 'all';
  limit = 60;
  renderRows();
}
function label(run) {
  return new Date(run.time).toLocaleString('ru-RU') + ' · ' + run.title + (run.suite ? ' (' + run.count + ')' : '') + (run.revision ? ' · ' + run.revision : '');
}
async function load(resetBase = true) {
  const serial = ++generation;
  const selected = runs.find(r => r.id === $('run').value);
  if (!selected) return;
  if (resetBase) {
    const older = runs.slice(runs.indexOf(selected)+1);
    $('base').replaceChildren(option('Без сравнения',''),...older.map(r => option(label(r),r.id)));
    const similar = older.find(r => r.suite === selected.suite && r.title === selected.title && r.count === selected.count);
    if (similar) $('base').value = similar.id;
  }
  const base = $('base').value;
  const [data, baseline] = await Promise.all([fetchReport(selected.id),base ? fetchReport(base) : null]);
  if (generation !== serial) return;
  current = data;
  previous = baseline;
  const areas = [...new Set(data.files.map(f => section(f.path)))].sort();
  const area = $('area').value;
  $('area').replaceChildren(option('Все разделы',''),...areas.map(a => option(a,a)));
  if (areas.includes(area)) $('area').value = area;
  const passed = data.cases.filter(c => c.status === 'passed').length;
  $('status').textContent = 'Прошло ' + passed + ' из ' + data.cases.length + ' · ' + data.files.length + ' файлов' + (previous ? ' · Изменение относительно выбранного прогона' : '');
  $('report').hidden = false;
  metrics();
  filters();
}
async function refresh(auto = false) {
  clearTimeout(timer);
  const index = await fetchReport();
  const old = $('run').value;
  const newest = runs[0]?.id;
  runs = index.runs.filter(r => r.state === 'ready');
  $('run').replaceChildren(...runs.map(r => option(label(r),r.id)));
  if (auto && old && old !== newest && runs.some(r => r.id === old)) $('run').value = old;
  if (runs.length) await load(!auto || old !== $('run').value);
  else $('status').textContent = 'Готовых отчётов пока нет. Запустите сценарий в редакторе.';
  if (index.runs[0]?.state === 'error') $('status').textContent += ' Ошибка отчёта — ' + index.runs[0].error;
  if (index.active || index.runs.some(r => r.state === 'processing')) {
    $('status').textContent += index.active ? ' Идёт прогон…' : ' Формируется отчёт…';
    timer = setTimeout(() => refresh(true).catch(error), 2500);
  }
}
function error(e) {
  $('status').textContent = e.message;
  $('report').hidden = true;
}
$('refresh').onclick = () => refresh().catch(error);
$('run').onchange = () => load().catch(error);
$('base').onchange = () => load(false).catch(error);
$('area').onchange = () => { metrics(); filters(); };
$('find').oninput = $('filter').onchange = () => { limit = 60; renderRows(); };
$('more').onclick = () => { limit += 100; renderRows(); };
for (const button of tabs) button.onclick = () => {
  tab = button.dataset.tab;
  for (const item of tabs) item.setAttribute('aria-pressed',String(item === button));
  filters();
};
refresh().catch(error);
