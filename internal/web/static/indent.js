"use strict";

(() => {
  const field = document.getElementById("yaml");
  const indent = "  ";

  field.addEventListener("keydown", event => {
    if (event.isComposing || event.ctrlKey || event.metaKey || event.altKey || field.readOnly) return;
    if (event.key === "Escape") {
      event.preventDefault();
      document.getElementById("mode-code").focus();
      return;
    }
    if (event.key !== "Tab") return;
    event.preventDefault();

    const text = field.value;
    const start = field.selectionStart;
    const end = field.selectionEnd;
    const direction = field.selectionDirection;
    let from = start;
    let to = end;
    let nextStart = start + indent.length;
    let nextEnd = nextStart;
    let replacement = indent;

    if (start !== end || event.shiftKey) {
      from = text.slice(0, start).lastIndexOf("\n") + 1;
      // A selection ending at column zero excludes that last line.
      const last = end > start ? end - 1 : end;
      const newline = text.indexOf("\n", last);
      to = newline === -1 ? text.length : newline;
      let position = from;
      nextStart = start;
      nextEnd = end;
      replacement = text.slice(from, to).split("\n").map(line => {
        const remove = event.shiftKey ? line.match(/^ {0,2}/)[0].length : 0;
        const added = event.shiftKey ? 0 : indent.length;
        if (start >= position) nextStart += added - Math.min(remove, start - position);
        if (end >= position) nextEnd += added - Math.min(remove, end - position);
        position += line.length + 1;
        return (event.shiftKey ? "" : indent) + line.slice(remove);
      }).join("\n");
      if (replacement === text.slice(from, to)) return;
    }

    field.setSelectionRange(from, to);
    // Native editing keeps the indentation change in the browser's undo stack.
    const command = replacement ? "insertText" : "delete";
    if (!document.execCommand?.(command, false, replacement)) {
      field.setRangeText(replacement, from, to);
      field.dispatchEvent(new Event("input", {bubbles: true}));
    }
    field.setSelectionRange(nextStart, nextEnd, direction);
  });
})();
