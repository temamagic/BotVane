package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

func TestRunIsolatesChatsAndCallbacksAndKeepsBatchedCalls(t *testing.T) {
	t.Setenv("BOTVANE_REPORTS_DIR", t.TempDir())
	const scenario = `schema_version: 2
name: Outbox isolation
chat_id: 7301
timeout_seconds: 3
steps:
  - {id: start, type: send_message, text: /start}
  - {id: menu, type: wait_call, method: sendMessage, save_as: menu_call}
  - id: menu_text
    type: assert
    assertion: {kind: text_equals, expected: Choose an option}
  - id: click
    type: click_button
    message_ref: menu_call
    selector: {callback_data: "menu:confirm"}
  - {id: acknowledge, type: wait_call, method: answerCallbackQuery}
  - id: acknowledge_params
    type: assert
    assertion: {kind: params_match, expected: {callback_query_id: cbq-2}}
  - {id: edit_first, type: wait_call, method: editMessageText}
  - id: edit_first_text
    type: assert
    assertion: {kind: text_equals, expected: Confirming}
  - {id: edit_second, type: wait_call, method: editMessageText}
  - id: edit_second_text
    type: assert
    assertion: {kind: text_equals, expected: Confirmed}
`
	file := filepath.Join(t.TempDir(), "isolation.yaml")
	if err := os.WriteFile(file, []byte(scenario), 0o600); err != nil {
		t.Fatal(err)
	}

	type call struct {
		Seq      int               `json:"seq"`
		Method   string            `json:"method"`
		Params   map[string]string `json:"params"`
		Status   int               `json:"status"`
		Response map[string]any    `json:"response"`
	}
	messageCall := func(method string, chatID, messageID int, text string, markup json.RawMessage) call {
		params := map[string]string{"chat_id": strconv.Itoa(chatID), "text": text}
		result := map[string]any{
			"message_id": messageID,
			"chat":       map[string]any{"id": chatID, "type": "private"},
			"text":       text,
		}
		if method == "editMessageText" {
			params["message_id"] = strconv.Itoa(messageID)
		}
		if markup != nil {
			params["reply_markup"] = string(markup)
			result["reply_markup"] = markup
		}
		return call{Method: method, Status: 200, Params: params, Response: map[string]any{"ok": true, "result": result}}
	}
	callbackCall := func(id string) call {
		return call{
			Method:   "answerCallbackQuery",
			Status:   200,
			Params:   map[string]string{"callback_query_id": id},
			Response: map[string]any{"ok": true, "result": true},
		}
	}
	markup := json.RawMessage(`{"inline_keyboard":[[{"text":"Confirm","callback_data":"menu:confirm"}]]}`)
	calls := []call{
		messageCall("sendMessage", 7301, 3, "Old menu", nil),
		messageCall("sendMessage", 7302, 3, "Another chat", nil),
		messageCall("sendMessage", 7301, 5, "Choose an option", markup),
		callbackCall("cbq-1"),
		callbackCall("cbq-2"),
		messageCall("editMessageText", 7302, 3, "Unrelated edit", nil),
		messageCall("editMessageText", 7301, 5, "Confirming", nil),
		messageCall("editMessageText", 7301, 5, "Confirmed", nil),
	}
	for index := range calls {
		calls[index].Seq = index + 1
	}

	var visible atomic.Int32
	visible.Store(1)
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && (r.URL.Path == "/sim/outbox" || r.URL.Path == "/sim/outbox/count"):
			since, _ := strconv.Atoi(r.URL.Query().Get("since"))
			countOnly := r.URL.Path == "/sim/outbox/count"
			method := r.URL.Query().Get("method")
			matches := []call{}
			for _, entry := range calls[:visible.Load()] {
				if (countOnly || entry.Seq > since) && (method == "" || strings.EqualFold(method, entry.Method)) {
					matches = append(matches, entry)
				}
			}
			response := map[string]any{"calls": matches}
			if countOnly {
				response = map[string]any{"count": len(matches)}
			}
			if err := json.NewEncoder(w).Encode(response); err != nil {
				t.Error(err)
			}
		case r.Method == http.MethodGet && r.URL.Path == "/sim/chat/7301":
			_, _ = w.Write([]byte(`{"chat_id":7301,"type":"private","messages":[{"message_id":5,
				"from":"bot","text":"Choose an option","keyboard":[[{"text":"Confirm","callback_data":"menu:confirm"}]]}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/sim/message":
			var request struct {
				ChatID int64  `json:"chat_id"`
				Text   string `json:"text"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.ChatID != 7301 || request.Text != "/start" {
				t.Errorf("message injection %+v, decode error %v", request, err)
				http.Error(w, "unexpected message", http.StatusBadRequest)
				return
			}
			visible.Store(3)
			_, _ = w.Write([]byte(`{"update_id":4,"message_id":4}`))
		case r.Method == http.MethodPost && r.URL.Path == "/sim/callback":
			var request struct {
				ChatID    int64  `json:"chat_id"`
				MessageID int64  `json:"message_id"`
				Data      string `json:"data"`
				Label     string `json:"label"`
			}
			err := json.NewDecoder(r.Body).Decode(&request)
			matchesButton := request.Data == "menu:confirm" || (request.Data == "" && request.Label == "Confirm")
			if err != nil || request.ChatID != 7301 || request.MessageID != 5 || !matchesButton {
				t.Errorf("callback injection %+v, decode error %v", request, err)
				http.Error(w, "unexpected tap", http.StatusBadRequest)
				return
			}
			// Both edits become visible in the same response, even with a method filter.
			visible.Store(int32(len(calls)))
			_, _ = w.Write([]byte(`{"update_id":6,"callback_query_id":"cbq-2"}`))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			http.NotFound(w, r)
		}
	}))
	defer fixture.Close()

	var out, diagnostics bytes.Buffer
	code := execute(t.Context(), []string{"run", "-url", fixture.URL, "-format", "json", file}, &out, &diagnostics)
	var report struct{ Status string }
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatalf("decode report: %v, stdout %q, stderr %q", err, out.String(), diagnostics.String())
	}
	if code != 0 || report.Status != "passed" {
		t.Fatalf("exit %d, stdout %s, stderr %q", code, out.String(), diagnostics.String())
	}
}
