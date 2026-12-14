"use strict";

(() => {
  const panel = document.getElementById("chat-panel");
  if (!panel) {
    return;
  }

  const pollInterval = 700;
  const retryInterval = 2500;
  let chatID = "";
  let chatRevision = 0;
  let controller = null;
  let timer;
  let refreshQueued = false;
  let busy = false;
  let sending = false;
  let pendingCallback = "";
  let replyKeyboardSignature = "";

  function element(tag, className = "", value = "") {
    const node = document.createElement(tag);
    node.className = className;
    node.textContent = value;
    return node;
  }

  function button(label, className, type = "button") {
    const node = element("button", className, label);
    node.type = type;
    return node;
  }

  const header = element("header", "bot-chat-header");
  const heading = element("h2", "", "Чат с ботом");
  heading.id = "chat-heading";
  panel.classList.add("panel");
  panel.setAttribute("aria-labelledby", heading.id);

  const connection = element("span", "bot-chat-connection");
  connection.setAttribute("role", "status");
  const title = element("div", "bot-chat-title");
  title.append(heading, connection);

  const idForm = element("form", "bot-chat-id-form");
  const idInput = element("input", "bot-chat-input");
  idInput.id = "bot-chat-id";
  idInput.type = "text";
  idInput.autocomplete = "off";
  idInput.spellcheck = false;
  const idLabel = element("label", "", "ID чата");
  idLabel.htmlFor = idInput.id;
  const idButton = button("Открыть", "button secondary", "submit");
  idForm.append(idLabel, idInput, idButton);
  const reset = button("Сбросить тестовые данные", "button secondary bot-chat-reset");
  reset.hidden = true;
  reset.title = "Восстанавливает исходное состояние пользователя для выбранного чата";
  header.append(title, idForm, reset);

  const conversation = element("div", "bot-chat-conversation");
  const viewport = element("div", "bot-chat-viewport");
  viewport.setAttribute("role", "region");
  viewport.setAttribute("aria-label", "Переписка");
  viewport.tabIndex = 0;
  const history = element("div", "bot-chat-history");
  const empty = element("p", "bot-chat-empty");
  const messages = element("div", "bot-chat-messages");
  const draftsList = element("div", "bot-chat-drafts");
  const latestAck = element("p", "bot-chat-ack");
  const latestAckLabel = element("strong");
  const latestAckText = element("span");
  latestAck.append(latestAckLabel, latestAckText);
  const earlierAcks = element("details", "bot-chat-earlier-acks");
  const earlierAcksSummary = element("summary");
  const earlierAcksList = element("div", "bot-chat-earlier-acks-list");
  earlierAcksList.tabIndex = 0;
  earlierAcksList.setAttribute("role", "region");
  earlierAcksList.setAttribute("aria-label", "Предыдущие ответы на кнопки");
  earlierAcks.append(earlierAcksSummary, earlierAcksList);
  latestAck.hidden = true;
  earlierAcks.hidden = true;
  const typing = element("p", "bot-chat-typing", "Бот печатает…");
  typing.hidden = true;
  typing.setAttribute("role", "status");
  history.append(empty, messages, draftsList, latestAck, earlierAcks, typing);
  viewport.append(history);

  const latest = button("К последним ↓", "button secondary bot-chat-latest");
  latest.hidden = true;
  conversation.append(viewport, latest);

  const replyKeyboard = element("div", "bot-chat-reply-keyboard");
  replyKeyboard.hidden = true;
  const loadStatus = element("p", "bot-chat-status bot-chat-error");
  loadStatus.setAttribute("role", "status");
  const actionStatus = element("p", "bot-chat-status");
  actionStatus.setAttribute("role", "status");
  const composer = element("form", "bot-chat-composer");
  const input = element("textarea", "bot-chat-input bot-chat-textarea");
  input.rows = 2;
  input.placeholder = "Сообщение";
  input.setAttribute("aria-label", "Сообщение");
  const send = button("Отправить", "button primary", "submit");
  composer.append(input, send);
  panel.append(header, conversation, replyKeyboard, loadStatus, actionStatus, composer);

  const mediaLabels = {
    photo: "Фото",
    document: "Документ",
    video: "Видео",
    audio: "Аудио",
    voice: "Голосовое сообщение",
    animation: "Анимация",
    video_note: "Видеосообщение",
    location: "Геопозиция",
    venue: "Место",
    contact: "Контакт",
    web_app_data: "Данные мини-приложения",
    invoice: "Счёт",
    successful_payment: "Платёж",
    refunded_payment: "Возврат платежа",
  };
  const buttonLabels = {
    url: "Ссылка",
    login_url: "Авторизация",
    web_app: "Мини-приложение",
    pay: "Оплата",
    callback_game: "Игра",
    switch_inline_query: "Inline-запрос",
    switch_inline_query_current_chat: "Inline-запрос",
    switch_inline_query_chosen_chat: "Inline-запрос",
    copy_text: "Копирование",
    request_contact: "Запрос контакта",
    request_location: "Запрос геопозиции",
    request_poll: "Запрос опроса",
    request_users: "Запрос пользователя",
    request_chat: "Запрос чата",
    request_managed_bot: "Запрос бота",
  };

  function setText(node, value) {
    if (node.textContent !== value) {
      node.textContent = value;
    }
  }

  function setConnection(state, label) {
    connection.dataset.state = state;
    setText(connection, label);
  }

  function setAction(label = "", error = false) {
    setText(actionStatus, label);
    actionStatus.classList.toggle("bot-chat-error", error);
  }

  function syncControls() {
    idInput.readOnly = busy || sending;
    idButton.disabled = busy || sending;
    reset.disabled = busy || sending || !chatID || chatID.startsWith("-");
    input.readOnly = busy || sending;
    send.disabled = busy || sending || !chatID || !input.value.trim();
    for (const control of panel.querySelectorAll("[data-chat-action]")) {
      control.disabled = busy || sending;
    }
  }

  function nearBottom() {
    return viewport.scrollHeight - viewport.scrollTop - viewport.clientHeight < 48;
  }

  function trackScroll() {
    latest.hidden = nearBottom();
  }

  function scrollToLatest() {
    viewport.scrollTop = viewport.scrollHeight;
    trackScroll();
  }

  function renderKeyboard(rows, action, callbackOnly = false, archived = false) {
    const keyboard = element("div", "bot-chat-keyboard");
    if (archived) {
      keyboard.setAttribute("role", "group");
      keyboard.setAttribute("aria-label", "Кнопки сообщения");
    }
    for (const row of rows) {
      if (!Array.isArray(row)) continue;
      const rowNode = element("div", "bot-chat-keyboard-row");
      for (const key of row) {
        if (typeof key?.text !== "string") continue;
        const node = button(key.text, "bot-chat-key");
        const special = Object.keys(buttonLabels).find((field) => Object.hasOwn(key, field));
        const callable = action && !special && (callbackOnly
          ? typeof key.callback_data === "string" && key.callback_data.length > 0
          : Boolean(key.text));
        if (callable) {
          node.dataset.chatAction = "";
          node.disabled = busy || sending;
          node.addEventListener("click", () => action(key));
        } else {
          node.disabled = true;
          if (!archived) {
            const hint = special ? buttonLabels[special] : "Действие";
            node.append(element("small", "", "Недоступно · " + hint));
          }
        }
        rowNode.append(node);
      }
      if (rowNode.childElementCount) keyboard.append(rowNode);
    }
    return keyboard;
  }

  const telegramTags = new Map([
    ["b", "strong"], ["strong", "strong"], ["i", "em"], ["em", "em"],
    ["u", "u"], ["ins", "u"], ["s", "s"], ["strike", "s"], ["del", "s"],
    ["a", "a"], ["code", "code"], ["pre", "pre"], ["br", "br"],
    ["blockquote", "blockquote"], ["tg-spoiler", "span"], ["tg-time", "time"],
  ]);

  function appendTelegramHTML(source, target) {
    for (const child of source.childNodes) {
      if (child.nodeType === Node.TEXT_NODE) {
        target.append(child.data);
        continue;
      }
      if (child.nodeType !== Node.ELEMENT_NODE) continue;
      const name = child.localName;
      if (["script", "style", "iframe", "object", "svg", "math", "template"].includes(name)) continue;
      const spoiler = name === "tg-spoiler" || (name === "span" && child.classList.contains("tg-spoiler"));
      let output = telegramTags.get(name);
      let href;
      if (name === "a") {
        try {
          const url = new URL(child.getAttribute("href"));
          if (["http:", "https:", "mailto:", "tg:", "ton:"].includes(url.protocol)) href = url.href;
        } catch { /* Invalid links are displayed as text. */ }
        if (!href) output = undefined;
      }
      if (spoiler) {
        const node = element("details", "bot-chat-spoiler");
        node.append(element("summary", "", "Спойлер"));
        appendTelegramHTML(child, node);
        target.append(node);
      } else if (output) {
        const node = element(output);
        if (href) {
          node.href = href;
          node.target = "_blank";
          node.rel = "noopener noreferrer";
        }
        appendTelegramHTML(child, node);
        target.append(node);
      } else {
        appendTelegramHTML(child, target);
      }
    }
  }

  function renderMessageText(text, html) {
    const node = element("div", "bot-chat-message-text");
    if (html) {
      const template = document.createElement("template");
      template.innerHTML = text;
      appendTelegramHTML(template.content, node);
    } else {
      node.textContent = text;
    }
    return node;
  }

  function renderMessage(message, { archived = false } = {}) {
    const outgoing = message.from === "user";
    const item = element("article", "bot-chat-message");
    item.classList.toggle("bot-chat-outgoing", outgoing);
    const bubble = element("div", "bot-chat-bubble");
    const sender = outgoing ? (message.username ? "@" + message.username : "Вы") : "Бот";
    bubble.append(element("p", "bot-chat-sender", sender));
    if (message.deleted) {
      bubble.append(element("p", "bot-chat-deleted", "Сообщение удалено"));
    } else {
      if (message.reply_to_message_id) {
        bubble.append(element("p", "bot-chat-reply", "Ответ на #" + message.reply_to_message_id));
      }
      let hasMedia = false;
      for (const [field, label] of Object.entries(mediaLabels)) {
        const media = message[field];
        if (media) {
          hasMedia = true;
          const detail = media.name || media.file_name || media.title || media.first_name;
          bubble.append(element("p", "bot-chat-media", detail ? label + " · " + detail : label));
        }
      }
      const html = !outgoing && typeof message.parse_mode === "string" && message.parse_mode.toLowerCase() === "html";
      if (message.text) {
        bubble.append(renderMessageText(message.text, html));
      }
      if (message.caption) {
        bubble.append(renderMessageText(message.caption, html));
      }
      if (!message.text && !message.caption && !hasMedia) {
        bubble.append(element("p", "bot-chat-media", "Сообщение без текста"));
      }
    }
    const meta = message.edited && !message.deleted ? "Изменено · #" : "#";
    bubble.append(element("p", "bot-chat-message-meta", meta + message.message_id));
    item.append(bubble);

    if (!message.deleted && message.keyboard?.length) {
      const action = !archived && message.from === "bot" ? (key) => tap(message.message_id, key.callback_data) : null;
      item.append(renderKeyboard(message.keyboard, action, true, archived));
    }
    return item;
  }

  function renderRecordedResponse(call) {
    const response = call?.response;
    if (call?.response_sent === false || !response) return null;
    const params = call.params || {};
    if (response.ok === false && typeof response.description === "string") {
      return element("p", "bot-chat-ack", response.description);
    }
    if (response.ok !== true) return null;
    if (call.method === "answerCallbackQuery" && response.result === true) {
      return renderEarlierAck({ text: params.text, show_alert: params.show_alert === "true" });
    }
    const result = response.result;
    if (!result || typeof result.message_id !== "number") return null;
    const markup = result.reply_markup;
    const keyboard = markup?.inline_keyboard ?? markup?.keyboard;
    return renderMessage({
      ...result,
      from: "bot",
      parse_mode: params.parse_mode ?? result.parse_mode,
      keyboard: Array.isArray(keyboard) ? keyboard : [],
      edited: Boolean(result.edit_date) || call.method.startsWith("editMessage"),
    }, { archived: true });
  }

  // Keep the nodes for unchanged entries so updates preserve selection and scroll.
  function reconcile(container, entries, keyOf, create) {
    const byKey = new Map(Array.from(container.children, (node) => [node.dataset.key, node]));
    let cursor = container.firstElementChild;
    for (const entry of entries) {
      const key = String(keyOf(entry));
      const signature = JSON.stringify(entry);
      const old = byKey.get(key);
      const node = old?.dataset.signature === signature ? old : create(entry);
      if (node !== old) {
        node.dataset.key = key;
        node.dataset.signature = signature;
      }
      if (node !== cursor) {
        container.insertBefore(node, cursor);
      } else {
        cursor = cursor.nextElementSibling;
      }
      if (old && old !== node) {
        if (old === cursor) {
          cursor = cursor.nextElementSibling;
        }
        old.remove();
      }
      byKey.delete(key);
    }
    for (const stale of byKey.values()) {
      stale.remove();
    }
  }

  function renderDraft(entry) {
    const draft = element("article", "bot-chat-message");
    const bubble = element("div", "bot-chat-bubble bot-chat-draft");
    bubble.append(
      element("p", "bot-chat-sender", "Черновик бота"),
      element("p", "bot-chat-message-text", entry.markdown),
    );
    draft.append(bubble);
    return draft;
  }

  function callbackLabel(answer) {
    return answer.show_alert ? "Уведомление бота" : "Ответ на кнопку";
  }

  function callbackText(answer) {
    return answer.text || "Нажатие подтверждено";
  }

  function renderEarlierAck(answer) {
    const notice = element("p", "bot-chat-ack-entry");
    notice.append(element("strong", "", callbackLabel(answer)), element("span", "", callbackText(answer)));
    return notice;
  }

  function renderAcknowledgments(callbacks) {
    const latest = callbacks.at(-1);
    latestAck.hidden = !latest;
    setText(latestAckLabel, latest ? callbackLabel(latest) : "");
    setText(latestAckText, latest ? callbackText(latest) : "");
    const earlier = callbacks.slice(0, -1);
    earlierAcks.hidden = !earlier.length;
    setText(earlierAcksSummary, "Предыдущие ответы на кнопки · " + earlier.length);
    reconcile(earlierAcksList, earlier, (answer) => answer.id, renderEarlierAck);
  }

  function renderTranscript(data) {
    const stick = nearBottom();
    const rows = data.messages || [];
    const drafts = data.drafts || [];
    const callbacks = data.callbacks || [];
    empty.hidden = Boolean(rows.length || drafts.length || callbacks.length || data.typing);
    setText(empty, "В этом чате пока нет сообщений.");
    reconcile(messages, rows, (message) => message.message_id, renderMessage);
    reconcile(draftsList, drafts, (draft) => draft.draft_id, renderDraft);
    renderAcknowledgments(callbacks);
    typing.hidden = !data.typing;
    const answer = pendingCallback && callbacks.find((entry) => entry.id === pendingCallback);
    if (answer) {
      pendingCallback = "";
      setAction(stick ? "" : callbackLabel(answer) + " · " + callbackText(answer));
    }

    const replyRows = data.keyboard_hidden ? [] : data.reply_keyboard?.keyboard || [];
    const signature = JSON.stringify(replyRows);
    if (replyKeyboardSignature !== signature) {
      replyKeyboardSignature = signature;
      replyKeyboard.replaceChildren();
      replyKeyboard.hidden = !replyRows.length;
      if (replyRows.length) {
        replyKeyboard.append(renderKeyboard(replyRows, (key) => deliverMessage(key.text)));
      }
    }
    if (stick) {
      scrollToLatest();
    } else {
      trackScroll();
    }
  }

  async function request(path, options) {
    const response = await fetch(path, options);
    if (!response.ok) {
      const body = await response.json().catch(() => ({}));
      throw new Error(body.error || "Ошибка запроса (" + response.status + ")");
    }
    return response.json();
  }

  function stopPolling() {
    window.clearTimeout(timer);
    refreshQueued = false;
    controller?.abort();
    controller = null;
  }

  async function poll() {
    if (!chatID || document.hidden) {
      return;
    }
    window.clearTimeout(timer);
    if (controller) {
      refreshQueued = true;
      return;
    }
    const current = new AbortController();
    controller = current;
    let delay = pollInterval;
    try {
      const path = "/api/chat?" + new URLSearchParams({ chat_id: chatID });
      const data = await request(path, { signal: current.signal, cache: "no-store" });
      if (controller !== current) {
        return;
      }
      renderTranscript(data);
      setConnection("ready", "tgfake подключён");
      setText(loadStatus, "");
    } catch (error) {
      if (controller !== current) {
        return;
      }
      delay = retryInterval;
      setConnection("error", "tgfake недоступен");
      setText(loadStatus, error.message);
      if (!messages.children.length) {
        setText(empty, "Ожидаем подключения…");
      }
    } finally {
      if (controller === current) {
        controller = null;
        if (refreshQueued) {
          refreshQueued = false;
          void poll();
        } else {
          timer = window.setTimeout(poll, delay);
        }
      }
    }
  }

  function open(value) {
    const raw = String(value).trim();
    const number = /^[+-]?\d{1,19}$/.test(raw) ? BigInt(raw) : 0n;
    if (number === 0n || number < -9223372036854775808n || number > 9223372036854775807n) {
      setAction("Введите ненулевой целочисленный ID чата.", true);
      return;
    }
    const next = String(number);
    idInput.value = next;
    setAction();
    if (next !== chatID) {
      stopPolling();
      chatID = next;
      chatRevision++;
      pendingCallback = "";
      input.value = "";
      messages.replaceChildren();
      draftsList.replaceChildren();
      earlierAcks.open = false;
      renderAcknowledgments([]);
      typing.hidden = true;
      replyKeyboard.replaceChildren();
      replyKeyboard.hidden = true;
      replyKeyboardSignature = "";
      empty.hidden = false;
      setText(empty, "Загружаем переписку…");
      setConnection("loading", "Подключаемся…");
      setText(loadStatus, "");
      trackScroll();
      syncControls();
    }
    return poll();
  }

  async function interact(path, data, onSuccess) {
    if (busy || sending || !chatID) {
      return;
    }
    const selected = chatID;
    const revision = chatRevision;
    sending = true;
    pendingCallback = "";
    setAction();
    syncControls();
    try {
      const result = await request(path, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ chat_id: selected, ...data }),
      });
      if (chatRevision === revision) {
        onSuccess(result);
        void poll();
      }
    } catch (error) {
      if (chatRevision === revision) {
        setAction(error.message, true);
        void poll();
      }
    } finally {
      sending = false;
      syncControls();
    }
  }

  reset.addEventListener("click", () => {
    void interact("/api/chat/reset", {}, () => {
      input.value = "";
      setAction("Тестовые данные чата сброшены.");
    });
  });
  request("/api/chat/reset").then(({ enabled }) => {
    reset.hidden = !enabled;
  }).catch(() => {});

  function deliverMessage(text, clearComposer = false) {
    if (!text.trim()) {
      return;
    }
    return interact("/api/chat/message", { text }, () => {
      if (clearComposer) {
        input.value = "";
      }
    });
  }

  function tap(messageID, callbackData) {
    return interact("/api/chat/callback", { message_id: messageID, data: callbackData }, (result) => {
      pendingCallback = result.callback_query_id || "";
      setAction("Нажатие передано боту.");
    });
  }

  function submitMessage(event) {
    event.preventDefault();
    void deliverMessage(input.value, true);
  }

  idForm.addEventListener("submit", (event) => {
    event.preventDefault();
    if (!busy && !sending) {
      void open(idInput.value);
    }
  });
  input.addEventListener("input", syncControls);
  input.addEventListener("keydown", (event) => {
    if (event.key === "Enter" && !event.shiftKey && !event.isComposing) {
      submitMessage(event);
    }
  });
  composer.addEventListener("submit", submitMessage);
  viewport.addEventListener("scroll", trackScroll, { passive: true });
  latest.addEventListener("click", () => {
    viewport.focus({ preventScroll: true });
    scrollToLatest();
  });
  document.addEventListener("visibilitychange", () => {
    if (document.hidden) {
      stopPolling();
    } else {
      void poll();
    }
  });

  window.BotChat = {
    open,
    refresh: poll,
    renderRecordedResponse,
    setBusy(value) {
      busy = Boolean(value);
      syncControls();
    },
  };
  void open("4242");
})();
