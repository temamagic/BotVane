package web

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

	"botvane/internal/runner"
)

func TestChatTranscriptAndInjection(t *testing.T) {
	const chatID = int64(9007199254740993)
	const transcript = `{"chat_id":9007199254740993, "typing":true,"messages":[
		{"message_id":1,"from":"bot","keyboard":[[{"text":"Да","callback_data":"answer:yes"},{"url":"https://example.com"}]]},
		{"message_id":2,"from":"bot","deleted":true,"keyboard":[[{"callback_data":"answer:yes"}]]},
		{"message_id":3,"from":"user","keyboard":[[{"callback_data":"answer:yes"}]]}
	],"callbacks":[{"id":"cbq-1","text":"Готово"}],"extra":{"future_field":9007199254740995}}`
	const sendResult = `{"update_id":4,"message_id":5}`
	const callbackResult = `{"update_id":6,"callback_query_id":"cbq-2"}`
	var taps atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") != "application/json" {
			t.Errorf("unexpected Accept: %q", r.Header.Get("Accept"))
		}
		if r.Method == http.MethodGet && r.URL.Path == "/sim/chat/9007199254740993" {
			_, _ = w.Write([]byte(transcript))
			return
		}
		var got chatInjection
		if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&got) != nil {
			t.Errorf("unexpected upstream request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch r.URL.Path {
		case "/sim/message":
			want := chatInjection{ChatID: -1000000000007, ChatType: "supergroup", Text: "  /start\n"}
			if got != want {
				t.Errorf("message = %+v, want %+v", got, want)
			}
			_, _ = w.Write([]byte(sendResult))
		case "/sim/callback":
			taps.Add(1)
			want := chatInjection{ChatID: chatID, UserID: chatID, MessageID: 1, Data: "answer:yes"}
			if got != want {
				t.Errorf("callback = %+v, want %+v", got, want)
			}
			_, _ = w.Write([]byte(callbackResult))
		default:
			t.Errorf("unexpected path: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()
	handler := editorHandler(t, t.TempDir(), upstream.URL)
	res := callChat(t, handler, http.MethodGet, "/api/chat?chat_id=9007199254740993", "", http.StatusOK)
	if res.Body.String() != transcript {
		t.Fatalf("transcript changed: %s", res.Body)
	}
	res = callChat(t, handler, http.MethodPost, "/api/chat/message", `{"chat_id":"-1000000000007","text":"  /start\n"}`, http.StatusOK)
	if res.Body.String() != sendResult {
		t.Fatalf("send result changed: %s", res.Body)
	}
	for _, invalid := range []struct {
		id   int
		data string
	}{{1, "wrong:data"}, {2, "answer:yes"}, {3, "answer:yes"}, {4, "answer:yes"}} {
		body := fmt.Sprintf(`{"chat_id":"9007199254740993","message_id":%d,"data":%q}`, invalid.id, invalid.data)
		callChat(t, handler, http.MethodPost, "/api/chat/callback", body, http.StatusConflict)
	}
	res = callChat(t, handler, http.MethodPost, "/api/chat/callback",
		`{"chat_id":"9007199254740993","message_id":1,"data":"answer:yes"}`, http.StatusOK)
	if res.Body.String() != callbackResult || taps.Load() != 1 {
		t.Fatalf("callback result %s, %d injections", res.Body, taps.Load())
	}
}

func TestChatRejectsInvalidInputAndUpstreamResponses(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sim/chat/1":
			http.Redirect(w, r, "/redirected", http.StatusFound)
		case "/sim/chat/2":
			_, _ = w.Write([]byte(`{"chat_id":2,"messages":[]} trailing`))
		case "/sim/chat/3":
			_, _ = w.Write([]byte(`{"chat_id":4,"messages":[]}`))
		default:
			t.Errorf("unexpected upstream request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()
	handler := editorHandler(t, t.TempDir(), upstream.URL)
	for _, id := range []string{"", "0", "1%2Fmore", "9223372036854775808"} {
		callChat(t, handler, http.MethodGet, "/api/chat?chat_id="+id, "", http.StatusBadRequest)
	}
	for _, body := range []string{`{"chat_id":1,"text":"hi"}`, `{"chat_id":"1","text":"   "}`, `{"chat_id":"1","text":"hi"}{}`} {
		callChat(t, handler, http.MethodPost, "/api/chat/message", body, http.StatusBadRequest)
	}
	for _, id := range []string{"1", "2", "3"} {
		callChat(t, handler, http.MethodGet, "/api/chat?chat_id="+id, "", http.StatusBadGateway)
	}

	req := httptest.NewRequest(http.MethodPost, "http://localhost/api/chat/message", strings.NewReader(`{"chat_id":"1","text":"hi"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://example.com")
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	assertStatus(t, res, http.StatusForbidden)
}

func TestChatActionsShareScenarioLock(t *testing.T) {
	arrived := make(chan struct{})
	release := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/sim/chat/1" {
			_, _ = w.Write([]byte(`{"chat_id":1,"messages":[]}`))
			return
		}
		t.Errorf("request reached upstream during run: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer upstream.Close()
	handler, err := newHandler(t.TempDir(), upstream.URL, func(context.Context, string, *runner.Scenario) runner.Report {
		close(arrived)
		<-release
		return runner.Report{Status: "passed"}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer close(release)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		handler.ServeHTTP(httptest.NewRecorder(), newRequest(http.MethodPost, "/api/run", scenario))
	}()
	select {
	case <-arrived:
	case <-finished:
		t.Fatal("run exited before acquiring the lock")
	case <-time.After(5 * time.Second):
		t.Fatal("run did not acquire the lock")
	}
	callChat(t, handler, http.MethodPost, "/api/chat/message", `{"chat_id":"1","text":"hi"}`, http.StatusConflict)
	callChat(t, handler, http.MethodPost, "/api/chat/callback", `{"chat_id":"1","message_id":1,"data":"a"}`, http.StatusConflict)
	callChat(t, handler, http.MethodGet, "/api/chat?chat_id=1", "", http.StatusOK)
}

func TestChatCallbackHoldsLockDuringLiveCheck(t *testing.T) {
	arrived := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/sim/chat/1" {
			t.Errorf("unexpected upstream request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		close(arrived)
		<-r.Context().Done()
	}))
	defer upstream.Close()
	handler := editorHandler(t, t.TempDir(), upstream.URL)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req := httptest.NewRequest(http.MethodPost, "http://localhost/api/chat/callback",
		strings.NewReader(`{"chat_id":"1","message_id":1,"data":"a"}`)).WithContext(ctx)
	req.Header.Set("Content-Type", "application/json")
	finished := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		finished <- res
	}()
	select {
	case <-arrived:
	case res := <-finished:
		t.Fatalf("callback exited before fetching the transcript: %s", res.Body)
	case <-time.After(5 * time.Second):
		t.Fatal("callback did not fetch the transcript")
	}
	call(t, handler, http.MethodPost, "/api/run", scenario, http.StatusConflict)
	callChat(t, handler, http.MethodPost, "/api/chat/message", `{"chat_id":"1","text":"hi"}`, http.StatusConflict)
	cancel()
	select {
	case res := <-finished:
		assertStatus(t, res, http.StatusBadGateway)
	case <-time.After(time.Second):
		t.Fatal("callback did not cancel its transcript request")
	}
}

func callChat(t *testing.T, h http.Handler, method, path, body string, status int) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	assertStatus(t, res, status)
	if contentType := res.Header().Get("Content-Type"); !strings.HasPrefix(contentType, "application/json") || !json.Valid(res.Body.Bytes()) {
		t.Fatalf("unexpected JSON response: %q %s", contentType, res.Body)
	}
	return res
}

func TestChatRequiresInjectionReceipt(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/sim/chat/1" {
			_, _ = w.Write([]byte(`{"chat_id":1,"messages":[{"message_id":1,"from":"bot","keyboard":[[{"callback_data":"ok"}]]}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"update_id":5}`))
	}))
	defer upstream.Close()
	h := editorHandler(t, t.TempDir(), upstream.URL)
	callChat(t, h, "POST", "/api/chat/message", `{"chat_id":"1","text":"hello"}`, http.StatusBadGateway)
	callChat(t, h, "POST", "/api/chat/callback", `{"chat_id":"1","message_id":1,"data":"ok"}`, http.StatusBadGateway)
}
