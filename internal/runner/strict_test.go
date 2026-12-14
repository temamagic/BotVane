package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestStrictAPIRequiresDeliveryAndSuccess(t *testing.T) {
	sent := false
	for _, tc := range []struct {
		status int
		body   string
		sent   *bool
		valid  bool
	}{
		{200, `{"ok":true}`, nil, true},
		{200, `{"ok":false}`, nil, false},
		{200, `{"ok":true}`, &sent, false},
		{400, `{"ok":true}`, nil, false},
		{200, `null`, nil, false},
		{200, `{}`, nil, false},
		{200, `bad`, nil, false},
	} {
		c := Call{Status: tc.status, Response: json.RawMessage(tc.body), ResponseSent: tc.sent}
		if (apiProblem(c) == "") != tc.valid {
			t.Errorf("unexpected result %+v", tc)
		}
	}
}

func TestStrictAPIScopedAndPaged(t *testing.T) {
	// The first page contains another chat. The second contains two failures
	// which are not targeted by any wait. A later successful wait stays usable.
	var injected atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sim/message":
			injected.Store(true)
			fmt.Fprint(w, `{"message_id":1}`)
		case "/sim/outbox/count":
			if injected.Load() {
				fmt.Fprint(w, `{"count":14}`)
			} else {
				fmt.Fprint(w, `{"count":10}`)
			}
		case "/sim/outbox":
			q := r.URL.Query()
			switch {
			case q.Get("method") == "sendMessage":
				fmt.Fprint(w, `{"calls":[{"seq":14,"method":"sendMessage","params":{"chat_id":"42","text":"done"},"status":200,"response":{"ok":true,"result":{"text":"done"}}}]}`)
			case q.Get("since") == "10":
				fmt.Fprint(w, `{"calls":[{"seq":11,"method":"sendMessage","params":{"chat_id":"7"},"status":403,"response":{"ok":false}}]}`)
			case q.Get("since") == "11":
				fmt.Fprint(w, `{"calls":[{"seq":12,"method":"editMessageText","params":{"chat_id":"42"},"status":400,"response":{"ok":false,"description":"not modified"}},{"seq":13,"method":"deleteMessage","params":{"chat_id":"42"},"status":200,"response_sent":false,"response":{"ok":true}},{"seq":14,"method":"sendMessage","params":{"chat_id":"42","text":"done"},"status":200,"response":{"ok":true,"result":{"text":"done"}}}]}`)
			default:
				t.Errorf("unexpected query %s", r.URL)
			}
		default:
			t.Errorf("unexpected request %s", r.URL)
		}
	}))
	defer srv.Close()
	sc := &Scenario{Name: "strict", TimeoutSeconds: 2, ChatID: 42, Steps: []Step{
		{Type: "send_message", ID: "send", Text: "hello"},
		{Type: "wait_call", ID: "wait", Method: "sendMessage"},
		{Type: "assert", ID: "check", Assertion: Assertion{Kind: "text_contains", Expected: "done"}},
	}}
	run, err := NewStepRun(srv.URL, sc)
	if err != nil {
		t.Fatal(err)
	}
	run.Next(WithStrictAPI(context.Background()))
	if run.Done() || run.Report().Status != "failed" {
		t.Fatal(run.Report())
	}
	for !run.Done() {
		run.Next(context.Background())
	}
	got := run.Report()
	if !got.StrictAPI || got.APIFailureCount() != 2 || len(got.Steps) != 3 || !strings.Contains(got.Error, "not modified") || got.Steps[2].Status != "passed" {
		t.Fatal(got)
	}
	injected.Store(false)
	if plain := Run(context.Background(), srv.URL, sc); plain.StrictAPI || plain.Status != "passed" {
		t.Fatal(plain)
	}
}

func TestAuditScopesAndJournalReset(t *testing.T) {
	a := apiAudit{since: 10, chats: map[int64]bool{42: true}, callbacks: map[string]bool{"a": true}, queries: map[string]bool{"b": true}, inline: map[string]bool{"c": true}}
	for key, id := range map[string]string{"chat_id": "42", "callback_query_id": "a", "inline_query_id": "b", "inline_message_id": "c"} {
		if !a.owns(Call{Params: map[string]string{key: id}}) || a.owns(Call{Params: map[string]string{key: "other"}}) {
			t.Error(key)
		}
	}
	for _, n := range []int{0, 12} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/sim/outbox/count" {
				fmt.Fprintf(w, `{"count":%d}`, n)
			} else {
				fmt.Fprint(w, `{"calls":[{"seq":12}]}`)
			}
		}))
		client, _ := newSimClient(srv.URL)
		run := execution{audit: &a, client: client, timeout: time.Second, chatID: 42}
		step := StepResult{Status: "passed"}
		run.checkAPI(context.Background(), &step)
		srv.Close()
		if step.Status != "error" {
			t.Fatal(step)
		}
	}
}
