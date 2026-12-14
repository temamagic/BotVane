(() => {
  'use strict';

  const yaml = window.YAML;
  const stepTypes = {
    fixture_event: 'Событие стенда',
    send_message: 'Отправить сообщение',
    my_chat_member: 'Изменить статус бота',
    replay_callback: 'Повторить старый callback',
    inline_query: 'Отправить inline-запрос',
    choose_inline_result: 'Выбрать inline-результат',
    send_media: 'Отправить медиа',
    wait_call: 'Дождаться вызова Bot API',
    click_button: 'Нажать inline-кнопку',
    assert: 'Проверить вызов',
  };
  const assertionKinds = {
    text_equals: 'Текст совпадает',
    text_contains: 'Текст содержит',
    text_not_contains: 'Текст не содержит',
    button_absent: 'Нет кнопки с указанной подписью',
    text_regex: 'Текст соответствует выражению',
    button_text: 'Есть кнопка с указанной подписью',
    button_urls: 'Кнопки ведут по указанным URL',
    params_contains: 'Подстроки в параметрах',
    params_match: 'Параметры содержат',
    params_equals: 'Параметры совпадают',
    response_contains: 'Ответ содержит',
    response_equals: 'Ответ совпадает',
  };
  const assertionGroup = kind => ({button_text: 'text', button_absent: 'text', button_urls: 'params'})[kind] ?? kind.split('_')[0];
  const selectors = { text: 'Точный текст', text_contains: 'Текст содержит', callback_data: 'Точные данные callback', callback_data_contains: 'Данные callback содержат' };
  const selectorKind = node => Object.keys(selectors).find(key => node?.has(key)) ?? 'text';
  const typeFields = {
    fixture_event: ['event', 'params'],
    send_message: ['text', 'entities'],
    my_chat_member: ['status'],
    replay_callback: ['message_ref', 'callback_data'],
    inline_query: ['query', 'chat_type', 'offset'],
    choose_inline_result: ['title', 'result_id'],
    send_media: ['media_type', 'data', 'file_name', 'mime_type', 'caption', 'width', 'height', 'duration'],
    wait_call: ['method', 'params', 'save_as'],
    click_button: ['selector', 'message_ref'],
    assert: ['assertion'],
  };
  const botMethods = [
    'sendMessage', 'editMessageText', 'editMessageReplyMarkup', 'answerCallbackQuery',
    'sendChatAction', 'sendPhoto', 'sendDocument', 'deleteMessage', 'getMe', 'answerInlineQuery', 'getFile',
  ];
  const numberFields = {
    chat_id: { label: 'ID чата', placeholder: '4242', min: -(2n ** 63n), max: 2n ** 63n - 1n },
    timeout_seconds: { label: 'Тайм-аут, с', placeholder: '5', min: 1n, max: 9223372036n },
  };

  // Keep the original numeric lexeme, including decimal digits JavaScript cannot represent.
  const extraInteger = {
    default: true,
    tag: 'tag:yaml.org,2002:int',
    format: 'LEGACY_INT',
    test: /^[+-]?(?:0[xX][0-9a-fA-F_]+|0[bB][01_]+|0[oO][0-7_]+|[0-9][0-9_]*_[0-9_]+)$/,
    resolve: text => parseInteger(text),
    stringify: node => node.source ?? String(node.value),
  };
  const parseOptions = {
    intAsBigInt: true,
    customTags: tags => [...tags.map(tag => {
      if (!/:(float|int)$/.test(tag.tag)) return tag;
      return { ...tag, stringify: (node, context) => node.source ?? tag.stringify(node, context) };
    }), extraInteger],
  };
  let documentNode;
  let serialized;
  let selected;
  let draftText;
  let draftErrors;
  let previousTypes;
  let list;
  let form;
  let summary;
  let nextLabelID = 1;

  function fail(path, message) {
    throw new Error(`${path} — ${message}`);
  }

  function parse(source) {
    const parsed = yaml.parseDocument(source, parseOptions);
    if (parsed.errors.length) fail('YAML', parsed.errors[0].message);
    return parsed;
  }

  function verifyMap(node, path) {
    if (!yaml.isMap(node) || (node.tag && node.tag !== 'tag:yaml.org,2002:map')) {
      fail(path, 'ожидается объект YAML');
    }
    for (const pair of node.items) {
      if (!yaml.isScalar(pair.key) || typeof pair.key.value !== 'string') {
        fail(path, 'ключи объекта должны быть строками');
      }
    }
    return node;
  }

  function verifyScalar(node, type, path) {
    if (!yaml.isScalar(node) || typeof node.value !== type ||
        (node.tag && node.tag !== `tag:yaml.org,2002:${{ string: 'str', boolean: 'bool', bigint: 'int' }[type]}`)) {
      fail(path, { string: 'ожидается строка', boolean: 'ожидается true или false', bigint: 'ожидается целое число' }[type]);
    }
  }

  function verifyOptional(map, key, type, path) {
    if (map.has(key)) verifyScalar(map.get(key, true), type, `${path}.${key}`);
  }

  function verifyParams(node, path) {
    for (const pair of verifyMap(node, path).items) {
      verifyScalar(pair.value, 'string', `${path}.${pair.key.value}`);
    }
  }

  function verifyResponse(node, path) {
    if (yaml.isMap(node)) {
      for (const pair of verifyMap(node, path).items) verifyResponse(pair.value, `${path}.${pair.key.value}`);
      return;
    }
    if (yaml.isSeq(node) && (!node.tag || node.tag === 'tag:yaml.org,2002:seq')) {
      node.items.forEach((value, index) => verifyResponse(value, `${path}[${index}]`));
      return;
    }
    if (!yaml.isScalar(node)) fail(path, 'ожидается значение JSON');
    const type = node.value === null ? 'null' : typeof node.value;
    const tags = { null: ['null'], string: ['str'], boolean: ['bool'], bigint: ['int'], number: ['float', 'int'] }[type];
    if (!tags || (node.tag && !tags.some(tag => node.tag === `tag:yaml.org,2002:${tag}`)) ||
        (type === 'number' && /^[-+]?\.(?:inf|nan)$/i.test(node.source ?? ''))) {
      fail(path, 'ожидается значение JSON');
    }
  }

  function verifyStep(node, path) {
    const step = verifyMap(node, path);
    verifyOptional(step, 'id', 'string', path);
    verifyScalar(step.get('type', true), 'string', `${path}.type`);
    const type = step.get('type');
    if (!Object.hasOwn(stepTypes, type)) fail(`${path}.type`, 'неизвестный тип шага');
    for (const key of ['description', 'text', 'event', 'method', 'save_as', 'message_ref']) verifyOptional(step, key, 'string', path);
    if (['send_media', 'inline_query', 'choose_inline_result'].includes(type)) {
      for (const key of typeFields[type]) verifyOptional(step, key, ['width', 'height', 'duration'].includes(key) ? 'bigint' : 'string', path);
    }
    if (type === 'send_message' && step.has('entities')) {
      const entities = step.get('entities', true);
      if (!yaml.isSeq(entities)) fail(path, 'ожидается список разметки');
      for (const entity of entities.items) {
        verifyMap(entity, path);
        for (const key of ['type', 'url', 'custom_emoji_id']) verifyOptional(entity, key, 'string', path);
        for (const key of ['offset', 'length']) verifyOptional(entity, key, 'bigint', path);
      }
    }
    for (const key of ['callback_data', 'status']) verifyOptional(step, key, 'string', path);
    if (step.has('params')) verifyParams(step.get('params', true), `${path}.params`);
    if (type === 'click_button' && step.has('selector')) {
      const selector = verifyMap(step.get('selector', true), `${path}.selector`);
      for (const key of Object.keys(selectors)) verifyOptional(selector, key, 'string', `${path}.selector`);
      if (Object.keys(selectors).filter(key => selector.has(key)).length > 1) fail(`${path}.selector`, 'выберите один способ поиска кнопки');
    }
    if (type === 'assert' && step.has('assertion')) {
      const at = `${path}.assertion`;
      const assertion = verifyMap(step.get('assertion', true), at);
      verifyOptional(assertion, 'kind', 'string', at);
      const kind = assertion.get('kind') ?? 'text_equals';
      if (!Object.hasOwn(assertionKinds, kind)) fail(`${at}.kind`, 'неизвестный вид проверки');
      verifyOptional(assertion, 'call_ref', 'string', at);
      verifyOptional(assertion, 'soft', 'boolean', at);
      if (!assertion.has('expected')) return;
      const expected = assertion.get('expected', true);
      if (assertionGroup(kind) === 'text') verifyScalar(expected, 'string', `${at}.expected`);
      if (assertionGroup(kind) === 'params') verifyParams(expected, `${at}.expected`);
      if (kind.startsWith('response_')) verifyResponse(expected, `${at}.expected`);
    }
  }

  function parseInteger(source) {
    const text = source.replaceAll('_', '');
    const digits = text.replace(/^[+-]/, '');
    const magnitude = BigInt(/^0[0-7]+$/.test(digits) ? `0o${digits.slice(1)}` : digits);
    return text.startsWith('-') ? -magnitude : magnitude;
  }

  function integerValue(node) {
    return node.source ? parseInteger(node.source) : node.value;
  }

  function load(source) {
    const parsed = parse(source);
    const root = verifyMap(parsed.contents, 'Сценарий');
    verifyScalar(root.get('schema_version', true), 'bigint', 'schema_version');
    if (integerValue(root.get('schema_version', true)) !== 2n) fail('schema_version', 'ожидается версия 2');
    verifyOptional(root, 'name', 'string', 'Сценарий');
    verifyOptional(root, 'description', 'string', 'Сценарий');
    for (const key of Object.keys(numberFields)) verifyOptional(root, key, 'bigint', 'Сценарий');
    if (root.has('fixtures')) verifyResponse(verifyMap(root.get('fixtures', true), 'fixtures'), 'fixtures');
    if (root.has('variables')) verifyParams(root.get('variables', true), 'variables');
    const sequence = root.get('steps', true);
    if (!yaml.isSeq(sequence) || (sequence.tag && sequence.tag !== 'tag:yaml.org,2002:seq')) fail('steps', 'ожидается список шагов');
    sequence.items.forEach((node, index) => verifyStep(node, `Шаг ${index + 1}`));
    // Ensure the tree can round-trip before replacing the current form draft.
    parsed.toString();
    documentNode = parsed;
    serialized = source;
    selected = sequence.items[0];
    draftText = new WeakMap();
    draftErrors = new Map();
    previousTypes = new WeakMap();
  }

  function root() {
    return documentNode.contents;
  }

  function steps() {
    return root().get('steps', true).items;
  }

  function source() {
    if (serialized !== undefined) return serialized;
    for (const key of Object.keys(numberFields)) {
      if (draftErrors.has(key)) throw new Error(draftErrors.get(key));
    }
    if (draftErrors.has('fixtures')) throw new Error(draftErrors.get('fixtures'));
    verifyUniqueKeys(root().get('variables', true), 'Переменные сценария', 'повторяющаяся переменная');
    for (const [index, step] of steps().entries()) {
      const assertion = step.get('type') === 'assert' ? step.get('assertion', true) : undefined;
      if (draftErrors.has(assertion)) fail(`Шаг ${index + 1}`, draftErrors.get(assertion));
      const maps = [step.get('params', true), assertion?.get('expected', true)];
      for (const map of maps) verifyUniqueKeys(map, `Шаг ${index + 1}`, 'повторяющийся параметр');
    }
    serialized = documentNode.toString({ lineWidth: 0 });
    return serialized;
  }

  function verifyUniqueKeys(map, path, duplicate) {
    if (!yaml.isMap(map)) return;
    const keys = new Set();
    for (const pair of map.items) {
      if (keys.has(pair.key.value)) fail(path, `${duplicate} «${pair.key.value}»`);
      keys.add(pair.key.value);
    }
  }

  function chatID() {
    if (!documentNode) return '4242';
    if (draftErrors.has('chat_id')) return '';
    return mappedChatID(root());
  }

  function mappedChatID(map) {
    if (!map.has('chat_id')) return '4242';
    const node = map.get('chat_id', true);
    verifyScalar(node, 'bigint', 'chat_id');
    if (/^[+-]?0\d*[89]\d*$/.test(node.source?.replaceAll('_', '') ?? '')) return '';
    const value = integerValue(node);
    const { min, max } = numberFields.chat_id;
    return value !== 0n && value >= min && value <= max ? String(value) : '';
  }

  function chatIDFromSource(source) {
    try {
      return mappedChatID(verifyMap(parse(source).contents, 'Сценарий'));
    } catch {
      return '';
    }
  }

  function setScalar(map, key, value) {
    const existing = map.get(key, true);
    const node = yaml.isScalar(existing) ? existing : documentNode.createNode(value);
    updateScalar(node, value);
    if (node !== existing) map.set(key, node);
  }

  function updateScalar(node, value) {
    node.value = value;
    delete node.source;
    delete node.format;
    // YAML 1.2 and go-yaml resolve some plain strings differently, including timestamps and 1_000.
    if (typeof value === 'string' && /^[-+.]?\d/.test(value) && node.type !== 'BLOCK_LITERAL' && node.type !== 'BLOCK_FOLDED') {
      node.type = 'QUOTE_DOUBLE';
    }
  }

  function ensureMap(map, key) {
    if (!map.has(key)) map.set(key, documentNode.createNode({}));
    return map.get(key, true);
  }

  function element(tag, className, content) {
    const node = document.createElement(tag);
    if (className) node.className = className;
    if (content !== undefined) node.textContent = content;
    return node;
  }

  function field(label, control) {
    const node = element('label', 'builder-field');
    const caption = element('span', '', label);
    caption.id = `builder-label-${nextLabelID++}`;
    const inputControl = control.matches('input, textarea, select') ? control : control.querySelector('input, textarea, select');
    inputControl.setAttribute('aria-labelledby', caption.id);
    node.append(caption, control);
    return node;
  }

  function input(value, update, options = {}) {
    const control = element(options.multiline ? 'textarea' : 'input', options.code ? 'builder-code' : '');
    control.value = value ?? '';
    control.autocomplete = 'off';
    control.spellcheck = !options.code;
    control.placeholder = options.placeholder ?? '';
    if (options.multiline) control.rows = options.rows ?? 3;
    if (options.inputMode) control.inputMode = options.inputMode;
    control.addEventListener('input', () => update(control.value, control));
    if (options.suggestions?.length) {
      const suggestions = element('datalist');
      suggestions.id = options.listID;
      for (const value of options.suggestions) {
        const option = element('option');
        option.value = value;
        suggestions.append(option);
      }
      control.setAttribute('list', suggestions.id);
      const group = element('span', 'builder-input-group');
      group.append(control, suggestions);
      return group;
    }
    return control;
  }

  function textField(map, key, label, options = {}) {
    const current = map.get(key);
    return field(label, input(current, value => {
      if (options.optional && !value) map.delete(key);
      else {
        setScalar(map, key, value);
        if (options.block && value.includes('\n')) map.get(key, true).type = 'BLOCK_LITERAL';
      }
      changed();
    }, { ...options, multiline: options.multiline || current?.includes('\n') }));
  }

  function numberField(key, { label, placeholder, min, max }) {
    const node = root().get(key, true);
    const control = input(draftText.get(root())?.[key] ?? (node ? String(integerValue(node)) : ''), value => {
      const drafts = draftText.get(root()) ?? {};
      drafts[key] = value;
      draftText.set(root(), drafts);
      if (value === '') root().delete(key);
      const number = /^[+-]?\d+$/.test(value) && BigInt(value);
      const valid = value === '' || (number !== false && min <= number && number <= max && number !== 0n);
      if (value && valid) setScalar(root(), key, number);
      const message = valid ? '' : `${label} — введите ${key === 'chat_id' ? 'ненулевое целое число в диапазоне int64' : 'целое число от 1 до 9223372036'}`;
      showDraftError(key, control, status, message);
      changed();
    }, { code: true, placeholder, inputMode: key === 'chat_id' ? 'text' : 'numeric' });
    const status = draftStatus(`builder-error-${key}`);
    const nodeField = field(label, control);
    nodeField.append(status);
    showDraftError(key, control, status, draftErrors.get(key) ?? '');
    return nodeField;
  }

  function draftStatus(id) {
    const status = element('small', 'builder-error');
    status.id = id;
    status.setAttribute('role', 'status');
    return status;
  }

  function showDraftError(key, control, status, message) {
    status.textContent = message;
    status.hidden = !message;
    if (message) {
      draftErrors.set(key, message);
      control.setAttribute('aria-invalid', 'true');
      control.setAttribute('aria-describedby', status.id);
    } else {
      draftErrors.delete(key);
      control.removeAttribute('aria-invalid');
      control.removeAttribute('aria-describedby');
    }
  }

  function selectField(label, values, current, update) {
    const select = element('select');
    for (const [value, caption] of Object.entries(values)) {
      const option = element('option', '', caption);
      option.value = value;
      select.append(option);
    }
    select.value = current;
    select.addEventListener('change', () => update(select.value));
    return field(label, select);
  }

  function button(label, action, className = '') {
    const control = element('button', `button secondary ${className}`, label);
    control.type = 'button';
    control.addEventListener('click', action);
    return control;
  }

  function changed() {
    serialized = undefined;
    if (selected && summary) updateSummary(summary, selected);
    document.getElementById('builder').dispatchEvent(new CustomEvent('builderchange', { bubbles: true }));
  }

  function editableMap(owner, key) {
    const node = owner.get(key, true) ?? documentNode.createNode({});
    return { node, attach: () => { if (!owner.has(key)) owner.set(key, node); } };
  }

  function parameters(owner, key, label, attach = () => {}) {
    const { node, attach: attachMap } = editableMap(owner, key);
    const variables = key === 'variables';
    const section = element(variables ? 'details' : 'section', 'builder-parameters');
    const heading = element(variables ? 'summary' : 'h4', '', label);
    if (variables) {
      section.id = 'builder-variables';
      section.open = node.items.length > 0;
    }
    const rows = element('div', 'builder-parameter-rows');
    const add = button(variables ? 'Добавить переменную' : 'Добавить параметр', () => {
      attach();
      attachMap();
      const existing = new Set(node.items.map(pair => pair.key.value));
      const name = nextName(variables ? 'var' : 'param', existing);
      const pair = new yaml.Pair(new yaml.Scalar(name), new yaml.Scalar(''));
      node.items.push(pair);
      drawRows();
      rows.lastElementChild.querySelector('input').select();
      changed();
    });
    section.append(heading, rows, add);
    drawRows();
    return section;

    function drawRows() {
      rows.replaceChildren();
      node.items.forEach((pair, index) => {
        const row = element('div', 'builder-parameter');
        const keyLabel = `${variables ? 'переменной' : 'параметра'} ${index + 1}`;
        const name = input(pair.key.value, value => {
          updateScalar(pair.key, value);
          changed();
        }, { code: true, placeholder: 'Имя' });
        name.setAttribute('aria-label', `Имя ${keyLabel}`);
        const value = input(pair.value.value, text => {
          updateScalar(pair.value, text);
          changed();
        }, { code: true, multiline: variables || pair.value.value.includes('\n'), rows: 2, placeholder: 'Значение' });
        value.setAttribute('aria-label', `Значение ${keyLabel}`);
        const remove = button('×', () => {
          node.items.splice(index, 1);
          drawRows();
          (rows.children[index]?.querySelector('input') ?? add).focus();
          changed();
        }, 'builder-remove-param');
        remove.setAttribute('aria-label', `${variables ? 'Удалить переменную' : 'Удалить параметр'} ${index + 1}`);
        row.append(name, value, remove);
        rows.append(row);
      });
    }
  }

  function nextName(prefix, used) {
    let index = 1;
    while (used.has(`${prefix}_${index}`)) index += 1;
    return `${prefix}_${index}`;
  }

  function references() {
    const earlier = steps().slice(0, steps().indexOf(selected));
    return earlier.filter(step => step.get('type') === 'wait_call').map(step => step.get('save_as')).filter(Boolean);
  }

  function selectorFields(step, container) {
    const { node: selector, attach } = editableMap(step, 'selector');
    const kind = selectorKind(selector);
    container.append(selectField('Выбрать кнопку по', selectors, kind, value => {
      attach();
      const pair = selector.items.find(item => item.key.value === kind);
      if (pair) pair.key.value = value;
      else setScalar(selector, value, '');
      drawForm('Выбрать кнопку по');
      changed();
    }));
    const current = selector.get(kind);
    container.append(field(selectors[kind], input(current, value => {
      attach();
      setScalar(selector, kind, value);
      changed();
    }, { code: kind.startsWith('callback_data'), multiline: current?.includes('\n') })));
    container.append(textField(step, 'message_ref', 'Сообщение из сохранённого вызова', {
      optional: true, code: true, placeholder: 'Последний вызов в текущем окне',
      suggestions: references(), listID: 'builder-message-refs',
    }));
  }

  function responseSource(value) {
    if (!value) return '';
    const payload = new yaml.Document(undefined, parseOptions);
    payload.contents = value;
    return payload.toString({ lineWidth: 0 });
  }

  function fixtureFields() {
    const section = element('details', 'builder-parameters');
    section.id = 'builder-fixtures';
    const status = draftStatus('builder-error-fixtures');
    const control = input(responseSource(root().get('fixtures', true)), value => {
      let message = '';
      try {
        if (!value.trim()) root().delete('fixtures');
        else {
          const node = verifyMap(parse(value).contents, 'fixtures');
          verifyResponse(node, 'fixtures');
          root().set('fixtures', node);
        }
      } catch (error) {
        message = error.message;
      }
      showDraftError('fixtures', control, status, message);
      changed();
    }, {code:true, multiline:true, rows:6, placeholder:'user: {language: en}'});
    section.append(element('summary', '', root().has('fixtures') ? 'Моки · настроены' : 'Моки'), field('Начальные данные чата (YAML)', control), status);
    return section;
  }

  function responseField(assertion, attach) {
    const status = draftStatus('builder-error-response');
    const control = input(draftText.get(assertion) ?? responseSource(assertion.get('expected', true)), value => {
      draftText.set(assertion, value);
      let message = '';
      try {
        const payload = parse(value);
        if (value.trim() === '' || !payload.contents) fail('Ожидаемый ответ', 'введите значение YAML или JSON');
        verifyResponse(payload.contents, 'Ожидаемый ответ');
        attach();
        const expected = payload.contents;
        if (payload.commentBefore) expected.commentBefore = [payload.commentBefore, expected.commentBefore].filter(Boolean).join('\n');
        if (payload.comment) expected.comment = [expected.comment, payload.comment].filter(Boolean).join('\n');
        assertion.set('expected', expected);
      } catch (error) {
        // Missing assertions may be edited before they exist in the YAML tree.
        attach();
        message = error.message;
      }
      showDraftError(assertion, control, status, message);
      changed();
    }, { code: true, multiline: true, rows: 6, placeholder: '{ok: true, result: true}' });
    const wrapper = field('Ожидаемый ответ (YAML или JSON)', control);
    wrapper.append(status);
    showDraftError(assertion, control, status, draftErrors.get(assertion) ?? '');
    return wrapper;
  }

  function assertionFields(step, container) {
    const { node: assertion, attach } = editableMap(step, 'assertion');
    const kind = assertion.get('kind') ?? 'text_equals';
    container.append(selectField('Вид проверки', assertionKinds, kind, value => {
      attach();
      const oldGroup = assertionGroup(kind);
      const newGroup = assertionGroup(value);
      if (oldGroup !== newGroup) {
        const drafts = previousTypes.get(assertion) ?? new Map();
        drafts.set(oldGroup, { node: assertion.get('expected', true), text: draftText.get(assertion), error: draftErrors.get(assertion) });
        previousTypes.set(assertion, drafts);
        const next = drafts.get(newGroup);
        const defaults = { text: '', params: {}, response: { ok: true } };
        // Replace the value node across kinds so the previous value keeps its metadata.
        const pair = assertion.items.find(item => item.key.value === 'expected');
        const expected = next ? next.node : documentNode.createNode(defaults[newGroup]);
        if (expected === undefined) assertion.delete('expected');
        else if (pair) pair.value = expected;
        else assertion.set('expected', expected);
        if (next?.text !== undefined) draftText.set(assertion, next.text);
        else draftText.delete(assertion);
        if (next?.error) draftErrors.set(assertion, next.error);
        else draftErrors.delete(assertion);
      }
      setScalar(assertion, 'kind', value);
      drawForm('Вид проверки');
      changed();
    }));
    const setExpected = value => {
      attach();
      if (!assertion.has('kind')) setScalar(assertion, 'kind', kind);
      setScalar(assertion, 'expected', value);
      changed();
    };
    if (assertionGroup(kind) === 'text') {
      const regex = kind === 'text_regex';
      container.append(field(regex ? 'Регулярное выражение Go' : 'Ожидаемый текст', input(assertion.get('expected'), setExpected, { multiline: true, code: regex })));
    } else if (assertionGroup(kind) === 'params') {
      const label = kind === 'button_urls' ? 'Подписи кнопок и их URL' : 'Ожидаемые параметры';
      container.append(parameters(assertion, 'expected', label, attach));
    } else {
      container.append(responseField(assertion, attach));
    }
    container.append(field('Сохранённый вызов для проверки', input(assertion.get('call_ref'), value => {
      attach();
      if (value) setScalar(assertion, 'call_ref', value);
      else assertion.delete('call_ref');
      changed();
    }, { code: true, placeholder: 'Последний вызов в текущем окне', suggestions: references(), listID: 'builder-call-refs' })));
    const soft = element('input');
    soft.type = 'checkbox';
    soft.checked = assertion.get('soft') === true;
    soft.addEventListener('change', () => {
      attach();
      setScalar(assertion, 'soft', soft.checked);
      changed();
    });
    const toggle = element('label', 'builder-checkbox');
    toggle.append(soft, element('span', '', 'Продолжить сценарий при несовпадении'));
    container.append(toggle);
  }

  function entityFields(step) {
    const section = element('section', 'builder-parameters');
    const list = step.get('entities', true) ?? documentNode.createNode([]);
    function refresh() {
      if (!list.items.length) step.delete('entities');
      else if (!step.has('entities')) step.set('entities', list);
      drawForm();
      changed();
    }
    list.items.forEach((entity, index) => {
      section.append(element('h4', '', 'Разметка ' + (index + 1)));
      section.append(textField(entity, 'type', 'Тип', {suggestions: ['custom_emoji','bot_command','mention','text_link','bold','italic','url','code'], listID:'entity-type-' + index}));
      for (const key of ['offset', 'length']) {
        section.append(field(key === 'offset' ? 'Начало (UTF-16)' : 'Длина (UTF-16)', input(String(entity.get(key) ?? ''), value => {
          setScalar(entity, key, /^\d+$/.test(value) ? BigInt(value) : value);
          changed();
        }, {inputMode:'numeric'})));
      }
      section.append(textField(entity,'custom_emoji_id','ID эмодзи',{optional:true}),
        textField(entity,'url','URL ссылки',{optional:true}),
        button('Удалить разметку', () => {list.items.splice(index,1);refresh();}));
    });
    section.append(button('Добавить разметку', () => {
      list.items.push(documentNode.createNode({type:'bold',offset:0n,length:BigInt(step.get('text')?.length || 1)}));
      refresh();
    }));
    return section;
  }

  function newFields(type) {
    switch (type) {
      case 'inline_query': return {query: '', chat_type: 'private'};
      case 'choose_inline_result': return {title: ''};
      case 'send_media': return {media_type: 'photo', data: ''};
      case 'fixture_event': return {event: ''};
      case 'my_chat_member': return {status:'kicked'};
      case 'replay_callback': return {message_ref:'',callback_data:''};
      case 'send_message': return { text: '' };
      case 'wait_call': return { method: 'sendMessage' };
      case 'click_button': return { selector: { text: '' } };
      case 'assert': return { assertion: { kind: 'text_equals', expected: '' } };
    }
  }

  function changeType(step, value) {
    const current = step.get('type');
    const drafts = previousTypes.get(step) ?? new Map();
    const fields = typeFields[current];
    drafts.set(current, step.items.filter(pair => fields.includes(pair.key.value)));
    previousTypes.set(step, drafts);
    step.items = step.items.filter(pair => !fields.includes(pair.key.value));
    setScalar(step, 'type', value);
    const existing = new Set(step.items.map(pair => pair.key.value));
    const pairs = drafts.get(value) ?? documentNode.createNode(newFields(value)).items;
    step.items.push(...pairs.filter(pair => !existing.has(pair.key.value)));
    drawForm('Тип шага');
    changed();
  }

  function updateSummary(row, step) {
    const type = step.get('type');
    row.kind.textContent = stepTypes[type];
    row.id.textContent = step.get('id') || 'Без ID';
    let value;
    if (type === 'inline_query') value = step.get('query');
    if (type === 'choose_inline_result') value = step.get('title') || step.get('result_id');
    if (type === 'send_media') value = [step.get('media_type'), step.get('file_name')].filter(Boolean).join(' · ');
    if (type === 'fixture_event') value = step.get('event');
    if (type === 'my_chat_member') value = step.get('status') === 'member' ? 'Разблокировать' : 'Заблокировать';
    if (type === 'replay_callback') value = step.get('callback_data');
    if (type === 'send_message') value = step.get('text');
    if (type === 'wait_call') value = step.get('method');
    if (type === 'click_button') {
      const selector = step.get('selector', true);
      value = selector?.get(selectorKind(selector));
    }
    if (type === 'assert') {
      const assertion = step.get('assertion', true);
      value = assertionKinds[assertion?.get('kind')];
    }
    const compact = String(value ?? '').replace(/\s+/gu, ' ').trim();
    row.detail.textContent = compact.length > 100 ? `${compact.slice(0, 100)}…` : compact;
    row.detail.hidden = !compact;
  }

  function drawList() {
    list.replaceChildren();
    summary = undefined;
    steps().forEach((step, index) => {
      const item = element('li');
      const row = button('', () => {
        selected = step;
        drawList();
        drawForm();
        summary.control.focus();
      }, 'builder-step');
      if (step === selected) row.setAttribute('aria-current', 'step');
      row.setAttribute('aria-controls', 'builder-step-fields');
      const copy = element('span', 'builder-step-copy');
      const id = element('span', 'builder-step-id');
      const kind = element('span', 'builder-step-kind');
      const detail = element('span', 'builder-step-detail');
      const parts = { control: row, id, kind, detail };
      copy.append(id, kind, detail);
      row.append(element('span', 'builder-step-number', String(index + 1)), copy);
      item.append(row);
      updateSummary(parts, step);
      list.append(item);
      if (step === selected) summary = parts;
    });
  }

  function moveStep(offset) {
    const index = steps().indexOf(selected);
    steps().splice(index, 1);
    steps().splice(index + offset, 0, selected);
    drawList();
    drawForm(offset < 0 ? 'Выше' : 'Ниже');
    changed();
  }

  function drawForm(focusLabel) {
    form.replaceChildren();
    if (!selected) {
      form.append(element('p', 'muted builder-step-empty', 'Добавьте первый шаг сценария.'));
      return;
    }
    const step = selected;
    const type = step.get('type');
    const index = steps().indexOf(step);
    const header = element('div', 'builder-form-header');
    const actions = element('div', 'builder-step-actions');
    const up = button('Выше', () => moveStep(-1));
    const down = button('Ниже', () => moveStep(1));
    up.disabled = index === 0;
    down.disabled = index === steps().length - 1;
    actions.append(up, down, button('Удалить', () => {
      steps().splice(index, 1);
      selected = steps()[Math.min(index, steps().length - 1)];
      drawList();
      drawForm();
      (summary?.control ?? document.getElementById('builder-add-step')).focus();
      changed();
    }, 'builder-danger'));
    header.append(element('h3', '', `Шаг ${index + 1}`), actions);
    const fields = element('div', 'builder-step-inputs');
    const identity = element('div', 'builder-step-identity');
    identity.append(textField(step, 'id', 'ID шага', { code: true }), selectField('Тип шага', stepTypes, type, value => changeType(step, value)));
    fields.append(identity, textField(step, 'description', 'Описание шага', { optional: true }));
    if (type === 'inline_query') {
      fields.append(textField(step, 'query', 'Запрос'), textField(step, 'chat_type', 'Тип чата', {optional:true, placeholder:'private', suggestions:['private','sender','group','supergroup','channel'],listID:'inline-chats'}), textField(step, 'offset', 'Смещение', {optional:true}));
    }
    if (type === 'choose_inline_result') {
      fields.append(textField(step, 'title', 'Заголовок результата', {optional:true}), textField(step, 'result_id', 'Или ID результата', {optional:true}));
    }
    if (type === 'send_media') {
      fields.append(textField(step, 'media_type', 'Тип медиа', {suggestions:['photo','video','document','animation','audio','voice','video_note'],listID:'media-types'}),
        textField(step, 'file_name', 'Имя файла', {optional:true}), textField(step, 'mime_type', 'Тип MIME', {optional:true}),
        textField(step, 'caption', 'Подпись', {optional:true}), textField(step, 'data', 'Данные файла в base64', {multiline:true,rows:3,code:true}));
      for (const [key,label] of Object.entries({width:'Ширина',height:'Высота',duration:'Длительность, с'})) {
        const control = input(String(step.get(key) ?? ''), value => {
          if (!value) step.delete(key);
          else setScalar(step, key, /^\d+$/.test(value) ? BigInt(value) : value);
          changed();
        }, {inputMode:'numeric'});
        fields.append(field(label,control));
      }
    }
    if (type === 'fixture_event') {
      fields.append(textField(step, 'event', 'Событие стенда'), parameters(step, 'params', 'Параметры события'));
    }
    if (type === 'send_message') fields.append(textField(step, 'text', 'Текст сообщения', { multiline: true, placeholder: '/start' }), entityFields(step));
    if (type === 'my_chat_member') fields.append(selectField('Действие', {kicked:'Заблокировать',member:'Разблокировать'}, step.get('status'), value => {
      setScalar(step,'status',value);
      changed();
    }));
    if (type === 'replay_callback') fields.append(textField(step,'message_ref','Сохранённый вызов'), textField(step,'callback_data','Данные старой кнопки',{code:true}));
    if (type === 'wait_call') {
      fields.append(textField(step, 'method', 'Метод Bot API', { code: true, suggestions: botMethods, listID: 'builder-methods' }));
      fields.append(textField(step, 'save_as', 'Сохранить вызов под именем', { code: true, optional: true }));
      fields.append(parameters(step, 'params', 'Параметры запроса'));
    }
    if (type === 'click_button') selectorFields(step, fields);
    if (type === 'assert') assertionFields(step, fields);
    form.append(header, fields);
    if (focusLabel) {
      const control = [...form.querySelectorAll('button, select')].find(item => !item.disabled &&
        (item.matches('button') ? item.textContent : item.labels[0]?.firstChild.textContent) === focusLabel);
      (control ?? summary?.control)?.focus();
    }
  }

  function render() {
    const host = document.getElementById('builder');
    host.replaceChildren();
    if (!documentNode) return;
    const metadata = element('div', 'builder-metadata');
    metadata.append(textField(root(), 'name', 'Название сценария'));
    for (const [key, spec] of Object.entries(numberFields)) metadata.append(numberField(key, spec));
    metadata.append(textField(root(), 'description', 'Описание сценария', { optional: true, multiline: true, rows: 2, block: true }));
    const body = element('div', 'builder-body');
    const navigation = element('div', 'builder-navigation');
    const header = element('div', 'builder-nav-header');
    const add = button('Добавить шаг', () => {
      const id = nextName('step', new Set(steps().map(step => step.get('id'))));
      const type = 'send_message';
      selected = documentNode.createNode({ id, type, ...newFields(type) });
      steps().push(selected);
      drawList();
      drawForm('Тип шага');
      changed();
    });
    add.id = 'builder-add-step';
    header.append(element('h3', '', 'Шаги'), add);
    list = element('ol', 'builder-step-list');
    list.setAttribute('aria-label', 'Шаги сценария');
    navigation.append(header, list);
    form = element('section', 'builder-step-form');
    form.id = 'builder-step-fields';
    form.setAttribute('aria-label', 'Настройки выбранного шага');
    body.append(navigation, form);
    host.append(metadata, parameters(root(), 'variables', 'Переменные сценария'), fixtureFields(), body);
    drawList();
    drawForm();
  }

  function nameFromSource(source) {
    try {
      const name = parse(source).get('name');
      return typeof name === 'string' ? name : '';
    } catch {
      return '';
    }
  }

  window.ScenarioBuilder = { load, source, render, chatID, chatIDFromSource, nameFromSource };
})();
