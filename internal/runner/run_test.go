package runner

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestButtonDataRequiresUniqueLiveCallback(t *testing.T) {
	messages := []chatMessage{
		{MessageID: 1, From: "bot", Deleted: true, Keyboard: [][]inlineButton{{{Text: "Confirm", CallbackData: "old"}}}},
		{MessageID: 2, From: "bot", Keyboard: [][]inlineButton{
			{{Text: "Confirm", CallbackData: "confirm"}, {Text: "Confirm", CallbackData: "alternate"}},
			{{Text: "Home"}, {Text: "Pay 15 credits", CallbackData: "pay:fixture:15"}},
		}},
		{MessageID: 3, From: "user", Keyboard: [][]inlineButton{{{Text: "Confirm", CallbackData: "foreign"}}}},
	}

	for _, test := range []struct {
		name      string
		id        int64
		selector  Selector
		want      string
		wantError string
	}{
		{name: "callback data", id: 2, selector: Selector{CallbackData: "confirm"}, want: "confirm"},
		{name: "partial label", id: 2, selector: Selector{TextContains: "15 credits"}, want: "pay:fixture:15"},
		{name: "partial callback", id: 2, selector: Selector{CallbackDataContains: "fixture"}, want: "pay:fixture:15"},
		{name: "ambiguous partial label", id: 2, selector: Selector{TextContains: "firm"}, wantError: "ambiguous"},
		{name: "partial link", id: 2, selector: Selector{TextContains: "Hom"}, wantError: "no inline callback"},
		{name: "ambiguous text", id: 2, selector: Selector{Text: "Confirm"}, wantError: "ambiguous"},
		{name: "obsolete data", id: 2, selector: Selector{CallbackData: "old"}, wantError: "no inline callback"},
		{name: "link", id: 2, selector: Selector{Text: "Home"}, wantError: "no inline callback"},
		{name: "deleted message", id: 1, selector: Selector{Text: "Confirm"}, wantError: "no longer exists"},
		{name: "user message", id: 3, selector: Selector{Text: "Confirm"}, wantError: "no longer exists"},
	} {
		t.Run(test.name, func(t *testing.T) {
			data, err := buttonData(messages, test.id, test.selector)
			if test.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantError) {
					t.Fatalf("buttonData returned %q, %v, want error %q", data, err, test.wantError)
				}
			} else if err != nil || data != test.want {
				t.Fatalf("buttonData returned %q, %v, want %q", data, err, test.want)
			}
		})
	}
}

func TestWaitDistinguishesPollTimeoutFromTransportFailure(t *testing.T) {
	step := Step{Method: "sendMessage"}
	ctx := t.Context()
	run := execution{
		client:      &simClient{baseURL: "http://tgfake.test"},
		chatID:      4242,
		timeout:     20 * time.Millisecond,
		windowStart: 1,
	}
	run.client.http = &http.Client{Transport: fixtureTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(`{"calls":[]}`)),
		}, nil
	})}
	if _, err := run.wait(ctx, step); !errors.Is(err, errWaitTimeout) {
		t.Fatalf("empty outbox returned %v, want wait timeout", err)
	}

	transportFailure := errors.New("connection dropped")
	run.client.http.Transport = fixtureTransport(func(*http.Request) (*http.Response, error) {
		return nil, transportFailure
	})
	if _, err := run.wait(ctx, step); !errors.Is(err, transportFailure) {
		t.Fatalf("disconnected outbox returned %v, want %v", err, transportFailure)
	}
}

func TestWaitPreservesBodyReadCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	run := execution{
		client: &simClient{
			baseURL: "http://tgfake.test",
			http: &http.Client{Transport: fixtureTransport(func(req *http.Request) (*http.Response, error) {
				body := io.MultiReader(strings.NewReader(`{"calls":[]}`), readerFunc(func([]byte) (int, error) {
					cancel()
					return 0, req.Context().Err()
				}))
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(body)}, nil
			})},
		},
		timeout: time.Second,
	}
	if _, err := run.wait(ctx, Step{Method: "sendMessage"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("wait returned %v, want cancellation", err)
	}
}

func TestWaitMatchesEquivalentChatIDButKeepsExactFilters(t *testing.T) {
	run := execution{chatID: 4242}
	call := Call{Method: "sendMessage", Params: map[string]string{"chat_id": " +04242 "}}
	step := Step{Method: "sendMessage"}
	if !run.matches(step, call) {
		t.Fatalf("equivalent chat ID %q was skipped", call.Params["chat_id"])
	}
	step.Params = map[string]string{"chat_id": "4242"}
	if run.matches(step, call) {
		t.Fatal("explicit wait filter must compare the exact recorded string")
	}
}

func TestWindowResetKeepsSavedCallReferences(t *testing.T) {
	run := execution{
		client: &simClient{
			baseURL: "http://tgfake.test",
			http: &http.Client{Transport: fixtureTransport(func(req *http.Request) (*http.Response, error) {
				if req.URL.Path != "/sim/outbox/count" {
					t.Errorf("unexpected cursor request %s", req.URL.Path)
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(`{"count":24}`)),
				}, nil
			})},
		},
		timeout:     time.Second,
		windowStart: 1,
		callbackID:  "cbq-3",
		lastMessage: 7,
		lastCall:    &Call{Seq: 13},
		usedCalls:   map[int64]bool{13: true},
	}
	saved := run.lastCall
	run.savedCalls = map[string]*Call{"menu": saved}

	if err := run.openWindow(t.Context()); err != nil {
		t.Fatal(err)
	}
	if run.windowStart != 24 || run.callbackID != "" || run.lastCall != nil || run.lastMessage != 0 || len(run.usedCalls) != 0 {
		t.Fatalf("action window carries stale state: %+v", run)
	}
	if run.savedCalls["menu"] != saved {
		t.Fatalf("action window dropped the saved call: %+v", run.savedCalls)
	}
}

type fixtureTransport func(*http.Request) (*http.Response, error)

func (f fixtureTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := req.Context().Err(); err != nil {
		return nil, err
	}
	return f(req)
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }
