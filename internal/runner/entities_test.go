package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTelegramStepValidation(t *testing.T) {
	for _, step := range []string{
		"type: my_chat_member, status: owner",
		"type: replay_callback, message_ref: missing, callback_data: old",
		"type: replay_callback, message_ref: menu, callback_data: '" + strings.Repeat("я", 33) + "'",
		"type: send_message, text: 🙂, entities: [{type: bold, offset: 1, length: 1}]",
		"type: send_message, text: 🙂, entities: [{type: bold, offset: 0, length: 1}]",
		"type: send_message, text: 🙂, entities: [{type: bold, offset: 0, length: 3}]",
		"type: send_message, text: 🙂, entities: [{type: custom_emoji, offset: 0, length: 2}]",
		"type: send_message, text: x, entities: [{type: bold, offset: 0, length: 1, url: test}]",
	} {
		if _, err := Parse([]byte(scenarioHeader + waitMenu + "  - {id: test, " + step + "}\n")); err == nil {
			t.Errorf("accepted %s", step)
		}
	}
}

func TestAdapterUpdates(t *testing.T) {
	sc, err := Parse([]byte(scenarioHeader + `  - id: emojis
    type: send_message
    text: 'a🙂'
    entities: [{type: custom_emoji, offset: 1, length: 2, custom_emoji_id: '123'}]
  - {id: block, type: my_chat_member, status: kicked}
  - {id: unblock, type: my_chat_member, status: member}
`))
	if err != nil {
		t.Fatal(err)
	}
	for _, enabled := range []bool{false, true} {
		var received []string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/fixture/start":
				fmt.Fprintf(w, `{"telegram_updates":%t}`, enabled)
			case "/fixture/finish":
				fmt.Fprint(w, "{}")
			case "/sim/outbox/count":
				fmt.Fprint(w, `{"count":0}`)
			case "/fixture/update":
				var v struct {
					ID, Type, Text, Status string
					Chat                   int64 `json:"chat_id"`
					Entities               []MessageEntity
				}
				if err := json.NewDecoder(r.Body).Decode(&v); err != nil || v.ID == "" || v.Chat != sc.ChatID {
					t.Errorf("update: %+v %v", v, err)
				}
				if v.Type == "send_message" && (len(v.Entities) != 1 || v.Entities[0].CustomEmojiID != "123" || v.Text != "a🙂") {
					t.Error(v)
				}
				received = append(received, v.Type+v.Status)
				fmt.Fprint(w, `{"ok":true}`)
			default:
				t.Errorf("unexpected %s", r.URL.Path)
			}
		}))
		ctx, err := WithFixture(context.Background(), server.URL)
		if err != nil {
			t.Fatal(err)
		}
		result := Run(ctx, server.URL, sc)
		server.Close()
		if enabled && (result.Status != "passed" || strings.Join(received, ",") != "send_message,my_chat_memberkicked,my_chat_membermember") {
			t.Error(result, received)
		}
		if !enabled && (result.Status != "error" || len(received) != 0) {
			t.Error(result)
		}
	}
}

func TestReplayOnlyOnSavedBotMessage(t *testing.T) {
	sc, err := Parse([]byte(scenarioHeader + `  - {id: card, type: wait_call, method: sendMessage, save_as: menu}
  - {id: legacy, type: replay_callback, message_ref: menu, callback_data: 'old:button'}
`))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []chatMessage{{MessageID: 13, From: "bot"}, {MessageID: 13, From: "bot", Deleted: true}, {MessageID: 13, From: "user"}} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/sim/outbox/count":
				fmt.Fprint(w, `{"count":0}`)
			case "/sim/outbox":
				fmt.Fprintf(w, `{"calls":[{"seq":1,"method":"sendMessage","status":200,"params":{"chat_id":"%d"},"response":{"ok":true,"result":{"message_id":13,"chat":{"id":%d}}}}]}`, sc.ChatID, sc.ChatID)
			case fmt.Sprintf("/sim/chat/%d", sc.ChatID):
				if err := json.NewEncoder(w).Encode(map[string]any{"chat_id": sc.ChatID, "messages": []chatMessage{m}}); err != nil {
					t.Error(err)
				}
			case "/sim/callback":
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["data"] != "old:button" || body["message_id"] != float64(13) || m.Deleted || m.From != "bot" {
					t.Error(body)
				}
				fmt.Fprint(w, `{"callback_query_id":"new"}`)
			default:
				t.Error(r.URL.Path)
			}
		}))
		result := Run(context.Background(), server.URL, sc)
		server.Close()
		if (result.Status == "passed") != (m.From == "bot" && !m.Deleted) {
			t.Error(m, result.Error)
		}
	}
}
