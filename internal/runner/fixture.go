package runner

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"
)

// The adapter is explicitly trusted by the operator. A scenario cannot choose
// a URL, follow redirects or route requests through an environment proxy.
type fixtureKey struct{}
type fixtureConfig struct{ origin, batch, file string }

func config(ctx context.Context) fixtureConfig {
	c, _ := ctx.Value(fixtureKey{}).(fixtureConfig)
	return c
}

func WithFixture(ctx context.Context, raw string) (context.Context, error) {
	u, err := url.Parse(raw)
	if err == nil && u.Scheme == "http" && u.User == nil && u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" && (u.Path == "" || u.Path == "/") {
		if ip, err := netip.ParseAddr(u.Hostname()); err == nil && ip.IsLoopback() {
			return context.WithValue(ctx, fixtureKey{}, fixtureConfig{origin: "http://" + u.Host}), nil
		}
	}
	return nil, errors.New("fixture-url должен быть локальным HTTP-адресом вида http://127.0.0.1:28134")
}

var fixtureHTTP = &http.Client{
	Timeout:       10 * time.Second,
	Transport:     &http.Transport{DisableKeepAlives: true},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (c fixtureConfig) post(ctx context.Context, path string, data any) (json.RawMessage, error) {
	body, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", c.origin+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-BotVane-Fixture", "scenario")
	req.Header.Set("Content-Type", "application/json")
	res, err := fixtureHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if err != nil {
		return nil, err
	}
	if res.StatusCode != 200 || !json.Valid(b) {
		var failure struct{ Error string }
		_ = json.Unmarshal(b, &failure)
		return nil, fmt.Errorf("fixture %s: %s %s", path, res.Status, failure.Error)
	}
	return b, nil
}

func WithCaseFile(ctx context.Context, file string) context.Context {
	c := config(ctx)
	c.file = file
	return context.WithValue(ctx, fixtureKey{}, c)
}

func BeginSuite(ctx context.Context) (context.Context, func() error) {
	c := config(ctx)
	if c.origin == "" {
		return ctx, func() error { return nil }
	}
	c.batch = rand.Text()
	return context.WithValue(ctx, fixtureKey{}, c), sync.OnceValue(func() error {
		_, err := c.post(context.Background(), "/fixture/complete", map[string]string{"batch": c.batch})
		return err
	})
}

func startCase(ctx context.Context, s *Scenario, run *execution) (func(string) error, error) {
	c := config(ctx)
	if c.origin == "" {
		for _, step := range s.Steps {
			if step.Type == "fixture_event" || step.needsAdapter() {
				return nil, fmt.Errorf("для %s нужен -fixture-url", step.Type)
			}
		}
		if s.Fixtures != nil {
			return nil, errors.New("для fixtures нужен -fixture-url локального стенда")
		}
		return nil, nil
	}
	id := rand.Text()
	// Do not abandon the lease on a browser disconnect between setup and
	// the first step. The adapter call has its own bounded timeout.
	reply, err := c.post(context.WithoutCancel(ctx), "/fixture/start", map[string]any{
		"batch": c.batch, "id": id, "name": s.Name, "file": c.file,
		"chat_id": s.ChatID, "fixtures": s.Fixtures,
	})
	if err != nil {
		return nil, err
	}
	var flags struct {
		WaitUpdates     bool `json:"wait_updates"`
		TelegramUpdates bool `json:"telegram_updates"`
		EventUpdates    bool `json:"event_updates"`
	}
	if err := json.Unmarshal(reply, &flags); err != nil {
		return nil, err
	}
	if flags.TelegramUpdates {
		run.telegramUpdate = func(ctx context.Context, step Step) error {
			if run.chatID <= 0 {
				return errors.New("нужен личный чат с положительным ID")
			}
			body := map[string]any{"id": id, "type": step.Type, "chat_id": run.chatID}
			if step.Type == "my_chat_member" {
				body["status"] = step.MemberStatus
			} else {
				body["text"] = step.Text
				body["entities"] = step.Entities
			}
			reply, err := c.post(ctx, "/fixture/update", body)
			if err != nil {
				return err
			}
			var ack struct {
				OK bool `json:"ok"`
			}
			if json.Unmarshal(reply, &ack) != nil || !ack.OK {
				return errors.New("адаптер не подтвердил обработку события")
			}
			return nil
		}
	}
	run.fixtureEvent = func(ctx context.Context, step Step) error {
		// An adapter can inject a replay while handling the event. Only move
		// the observation window if it actually delivered an update.
		var before int64
		if flags.EventUpdates {
			cursorCtx, cancel := context.WithTimeout(ctx, run.timeout)
			defer cancel()
			cursor, err := run.client.cursor(cursorCtx)
			if err != nil {
				return err
			}
			before = cursor
		}
		reply, err := c.post(ctx, "/fixture/event", map[string]any{"id": id, "event": step.Event, "params": step.Params})
		if err != nil {
			return err
		}
		var response struct {
			ChatID     *int64 `json:"chat_id"`
			CallbackID string `json:"callback_query_id"`
			MessageID  int64  `json:"message_id"`
		}
		if err := json.Unmarshal(reply, &response); err != nil {
			return err
		}
		if response.ChatID != nil {
			if *response.ChatID <= 0 {
				return errors.New("fixture event returned invalid private chat_id")
			}
			run.chatID = *response.ChatID
			run.savedCalls = make(map[string]*Call)
			return run.openWindow(ctx)
		}
		if flags.EventUpdates && (response.CallbackID != "" || response.MessageID > 0) {
			run.resetWindow(before)
			run.callbackID = response.CallbackID
		}
		return nil
	}
	if flags.WaitUpdates {
		run.waitUpdate = func(ctx context.Context, kind, key string) error {
			_, err := c.post(ctx, "/fixture/wait", map[string]string{"id": id, "type": kind, "key": key})
			return err
		}
	}
	return func(status string) error {
		_, err := c.post(context.Background(), "/fixture/finish", map[string]string{"id": id, "status": status})
		return err
	}, nil
}

func (r *StepRun) closeCase(status string) error {
	if r.finishCase == nil {
		return nil
	}
	finish := r.finishCase
	r.finishCase = nil
	return finish(status)
}

// Close releases the probe if a manual run is stopped or expires.
func (r *StepRun) Close() { _ = r.closeCase("stopped"); r.done = true }

func Coverage(ctx context.Context, id string) (json.RawMessage, error) {
	c := config(ctx)
	if c.origin == "" {
		return nil, errors.New("для просмотра покрытия запустите BotVane с -fixture-url")
	}
	if len(id) > 64 || strings.ContainsAny(id, "/\\.") {
		return nil, errors.New("неверный ID отчёта")
	}
	return c.post(ctx, "/fixture/coverage", map[string]string{"id": id})
}
