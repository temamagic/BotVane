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

func TestEventValidation(t *testing.T) {
	for _, step := range []string{
		"type: choose_inline_result, title: test",
		"type: inline_query, chat_type: unknown, query: foo",
		"type: inline_query, query: 5",
		"type: send_media, media_type: photo, data: '***'",
		"type: send_media, media_type: video, duration: -1, data: YQ==",
		"type: send_media, media_type: unknown, data: YQ==",
		"type: send_media, media_type: document, data: YQ==, path: file",
	} {
		if _, err := Parse([]byte(scenarioHeader + "  - {id: test, " + step + "}\n")); err == nil {
			t.Errorf("accepted %s", step)
		}
	}
	for _, kind := range []string{"photo", "document", "video", "audio", "voice", "animation", "video_note"} {
		if _, err := Parse([]byte(scenarioHeader + "  - {id: test, type: send_media, media_type: " + kind + ", data: YQ==}\n")); err != nil {
			t.Error(err)
		}
	}
}

func TestInlineAnswerAndChoiceUseCurrentQuery(t *testing.T) {
	sc, err := Parse([]byte(scenarioHeader + `  - {id: ask, type: inline_query, query: "", chat_type: sender}
  - {id: result, type: wait_call, method: answerInlineQuery}
  - {id: choose, type: choose_inline_result, title: Token}
  - {id: change, type: wait_call, method: editMessageText}
  - {id: photo, type: send_media, media_type: video, duration: 2, data: YQ==, caption: demo}
`))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input map[string]any
		if r.Method == "POST" {
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
				t.Error(err)
			}
		}
		switch r.URL.Path {
		case "/sim/outbox/count":
			fmt.Fprint(w, `{"count":0}`)
		case "/sim/inline":
			if input["user_id"] != float64(sc.ChatID) || input["query"] != "" || input["chat_type"] != "sender" {
				t.Errorf("query %v", input)
			}
			fmt.Fprint(w, `{"inline_query_id":"q"}`)
		case "/sim/outbox":
			fmt.Fprint(w, `{"calls":[
    {"seq":1,"method":"answerInlineQuery","params":{"inline_query_id":"other"}},
    {"seq":2,"method":"answerInlineQuery","status":200,"params":{"inline_query_id":"q","results":"[{\"id\":\"dynamic\",\"title\":\"Token\"}]"}},
    {"seq":3,"method":"editMessageText","params":{"inline_message_id":"wrong"}},
    {"seq":4,"method":"editMessageText","params":{"inline_message_id":"right"}}]}`)
		case "/sim/inline/choose":
			if input["inline_query_id"] != "q" || input["result_id"] != "dynamic" {
				t.Errorf("choice %v", input)
			}
			fmt.Fprint(w, `{"message_id":1,"inline_message_id":"right"}`)
		case "/sim/media":
			if input["type"] != "video" || input["caption"] != "demo" || input["duration"] != float64(2) || input["data"] != "YQ==" {
				t.Errorf("media %v", input)
			}
			fmt.Fprint(w, `{"message_id":2}`)
		default:
			t.Errorf("unexpected %s", r.URL)
		}
	}))
	defer server.Close()
	report := Run(context.Background(), server.URL, sc)
	if report.Status != "passed" || report.Steps[1].Call.Seq != 2 || report.Steps[3].Call.Seq != 4 {
		t.Fatalf("%+v", report)
	}
	answer := &Call{Status: 200, Params: map[string]string{"results": `[{"id":"a","title":"same"},{"id":"b","title":"same"}]`}}
	if _, err := selectResult(answer, Step{Title: "same"}); err == nil {
		t.Fatal("ambiguous choice accepted")
	}
	if _, err := selectResult(answer, Step{ResultID: "missing"}); err == nil {
		t.Fatal("absent choice accepted")
	}
}

func TestFixtureLifecycle(t *testing.T) {
	sc, err := Parse([]byte("schema_version: 2\nname: Fixture\nvariables: {label: Example}\nfixtures: {items: [{name: '{{label}}', price: 0.1}]}\nsteps:\n" + sendStart + "  - {id: change, type: fixture_event, event: price, params: {value: '{{label}}'}}\n" + waitMenu))
	if err != nil {
		t.Fatal(err)
	}
	if got := Run(context.Background(), "http://127.0.0.1:1", sc); got.Status != "error" || !strings.Contains(got.Error, "-fixture-url") {
		t.Fatal(got)
	}
	for _, raw := range []string{"http://example.org", "https://127.0.0.1", "http://127.0.0.1/path", "http://user@127.0.0.1"} {
		if _, err := WithFixture(context.Background(), raw); err == nil {
			t.Fatal(raw)
		}
	}
	var paths []string
	var id, batch string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		var input map[string]any
		if strings.HasPrefix(r.URL.Path, "/fixture/") {
			if r.Header.Get("X-BotVane-Fixture") != "scenario" {
				t.Error("missing header")
			}
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
				t.Error(err)
			}
		}
		switch r.URL.Path {
		case "/fixture/start":
			id, batch = input["id"].(string), input["batch"].(string)
			data, _ := json.Marshal(input["fixtures"])
			if id == "" || batch == "" || string(data) != `{"items":[{"name":"Example","price":0.1}]}` {
				t.Errorf("start %v", input)
			}
			fmt.Fprint(w, `{"wait_updates":true}`)
		case "/fixture/event":
			if input["id"] != id || input["event"] != "price" || input["params"].(map[string]any)["value"] != "Example" {
				t.Error(input)
			}
			fmt.Fprint(w, `{"chat_id":123456}`)
		case "/fixture/wait":
			if input["id"] != id || input["type"] != "message" || input["key"] != "42" {
				t.Error(input)
			}
			fmt.Fprint(w, `{}`)
		case "/fixture/finish":
			if input["id"] != id || input["status"] != "stopped" {
				t.Error(input)
			}
			fmt.Fprint(w, `{}`)
		case "/fixture/complete":
			if input["batch"] != batch {
				t.Error(input)
			}
			fmt.Fprint(w, `{}`)
		case "/sim/outbox/count":
			fmt.Fprint(w, `{"count":0}`)
		case "/sim/message":
			fmt.Fprint(w, `{"message_id":42}`)
		default:
			t.Errorf("unexpected %s", r.URL)
		}
	}))
	defer server.Close()
	ctx, err := WithFixture(context.Background(), server.URL)
	if err != nil {
		t.Fatal(err)
	}
	ctx, finish := BeginSuite(ctx)
	run, err := NewStepRun(server.URL, sc)
	if err != nil {
		t.Fatal(err)
	}
	run.Next(ctx)
	run.execution.savedCalls["old"] = &Call{}
	run.Next(ctx)
	if run.execution.chatID != 123456 || len(run.execution.savedCalls) != 0 {
		t.Fatal("fixture changed chats without isolating old calls")
	}
	run.Close()
	run.Close()
	finish()
	if got := strings.Join(paths, ","); got != "/fixture/start,/sim/outbox/count,/sim/message,/fixture/wait,/fixture/event,/sim/outbox/count,/fixture/finish,/fixture/complete" {
		t.Fatal(got)
	}
}

func TestInlineEditsAndButtonIsolation(t *testing.T) {
	call := &Call{Method: "editMessageText", Status: 200, Params: map[string]string{"inline_message_id": "chosen", "reply_markup": `{"inline_keyboard":[[{"text":"Metric","callback_data":"q"}]]}`}, Response: json.RawMessage(`{"ok":true,"result":true}`)}
	if b, ok := callInlineButtons(call); !ok || len(b) != 1 || b[0].Text != "Metric" {
		t.Fatal(b, ok)
	}
	e := execution{inlineMessage: "chosen", inlineChatMessage: 12}
	if e.messageID(call) != 12 {
		t.Fatal("inline message lost")
	}
	messages := []chatMessage{{MessageID: 12, From: "user", Keyboard: [][]inlineButton{{{Text: "Metric", CallbackData: "q"}}}}}
	if _, err := buttonData(messages, 12, Selector{Text: "Metric"}); err == nil {
		t.Fatal("ordinary user message accepted")
	}
	if data, err := selectedButton(messages, 12, Selector{Text: "Metric"}, true); err != nil || data != "q" {
		t.Fatal(data, err)
	}
	e.resetWindow(9)
	if e.messageID(call) != 0 || e.inlineMessage != "" {
		t.Fatal("stale inline message")
	}
	delete(call.Params, "inline_message_id")
	if _, ok := callInlineButtons(call); ok {
		t.Fatal("ordinary chat accepted without a Message")
	}
	call.Params["inline_message_id"] = "chosen"
	call.Response = json.RawMessage(`{"ok":false,"error_code":400}`)
	if _, ok := callInlineButtons(call); ok {
		t.Fatal("failed inline edit accepted")
	}
}

func TestFixtureReplayUsesItsOwnCallback(t *testing.T) {
	sc, err := Parse([]byte(scenarioHeader + `  - {id: replay, type: fixture_event, event: replay}
  - {id: answer, type: wait_call, method: answerCallbackQuery}
`))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/fixture/start":
			fmt.Fprint(w, `{"event_updates":true}`)
		case "/sim/outbox/count":
			fmt.Fprint(w, `{"count":1}`)
		case "/fixture/event":
			fmt.Fprint(w, `{"callback_query_id":"new"}`)
		case "/sim/outbox":
			fmt.Fprint(w, `{"calls":[{"seq":1,"method":"answerCallbackQuery","params":{"callback_query_id":"new"}},{"seq":2,"method":"answerCallbackQuery","params":{"callback_query_id":"other"}},{"seq":3,"method":"answerCallbackQuery","params":{"callback_query_id":"new"}}]}`)
		case "/fixture/finish", "/fixture/complete":
			fmt.Fprint(w, `{}`)
		default:
			t.Errorf("unexpected %s", r.URL)
		}
	}))
	defer server.Close()
	ctx, err := WithFixture(context.Background(), server.URL)
	if err != nil {
		t.Fatal(err)
	}
	got := Run(ctx, server.URL, sc)
	if got.Status != "passed" || got.Steps[1].Call.Seq != 3 {
		t.Fatal(got)
	}
}
