package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

type strictKey struct{}

// WithStrictAPI checks Bot API delivery, including calls no wait_call selected.
func WithStrictAPI(ctx context.Context) context.Context {
	return context.WithValue(ctx, strictKey{}, true)
}

// Keep all identities until the end of the scenario. An update may finish
// after another callback or after a fixture has switched to a second chat.
type apiAudit struct {
	since                      int64
	chats                      map[int64]bool
	callbacks, queries, inline map[string]bool
}

func (r *execution) startAudit(ctx context.Context) error {
	c, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	seq, err := r.client.cursor(c)
	if err != nil {
		return err
	}
	r.audit = &apiAudit{since: seq, chats: map[int64]bool{r.chatID: true}, callbacks: map[string]bool{}, queries: map[string]bool{}, inline: map[string]bool{}}
	return nil
}

func (a *apiAudit) owns(c Call) bool {
	p := c.Params
	if raw, ok := p["chat_id"]; ok {
		id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
		return err == nil && a.chats[id]
	}
	return a.callbacks[p["callback_query_id"]] || a.queries[p["inline_query_id"]] || a.inline[p["inline_message_id"]]
}

func (r Report) APIFailureCount() int {
	n := 0
	for _, s := range r.Steps {
		n += len(s.APIFailures)
	}
	return n
}

func apiProblem(c Call) string {
	var reply struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
	}
	err := json.Unmarshal(c.Response, &reply)
	reason := reply.Description
	switch {
	case c.ResponseUnsent():
		reason = "ответ не отправлен"
	case err != nil:
		reason = "ответ отсутствует или повреждён"
	case c.Status >= 200 && c.Status < 300 && reply.OK:
		return ""
	case reason == "":
		reason = "нет успешного ответа Bot API"
	}
	return fmt.Sprintf("%s #%d · HTTP %d · %s", c.Method, c.Seq, c.Status, reason)
}

func (r *execution) checkAPI(ctx context.Context, result *StepResult) {
	a := r.audit
	a.chats[r.chatID] = true
	if r.callbackID != "" {
		a.callbacks[r.callbackID] = true
	}
	if r.inlineID != "" {
		a.queries[r.inlineID] = true
	}
	if r.inlineMessage != "" {
		a.inline[r.inlineMessage] = true
	}
	c, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	// Snapshot the upper bound so a busy shared outbox cannot keep us polling.
	end, err := r.client.cursor(c)
	if err == nil && end < a.since {
		err = fmt.Errorf("сброшен журнал tgfake")
	}
	var problems []string
	// Some calls (for example getMe) have no chat or query key. Only
	// attribute those to the scenario if a wait explicitly selected them.
	if result.Type == "wait_call" && result.Call != nil && !a.owns(*result.Call) {
		if problem := apiProblem(*result.Call); problem != "" {
			result.APIFailures = append(result.APIFailures, *result.Call)
			problems = append(problems, problem)
		}
	}
	for err == nil && a.since < end {
		var calls []Call
		calls, err = r.client.calls(c, "", a.since)
		if err != nil {
			break
		}
		before := a.since
		for _, call := range calls {
			if call.Seq <= a.since || call.Seq > end {
				continue
			}
			if call.Seq != a.since+1 {
				err = fmt.Errorf("пропуск в журнале tgfake после #%d", a.since)
				break
			}
			a.since = call.Seq
			if !a.owns(call) {
				continue
			}
			if reason := apiProblem(call); reason != "" {
				result.APIFailures = append(result.APIFailures, call)
				problems = append(problems, reason)
			}
		}
		if a.since == before && err == nil {
			err = fmt.Errorf("пустая страница журнала tgfake после #%d", before)
		}
	}
	if err != nil {
		result.Status = "error"
		problems = append(problems, "проверка Bot API: "+err.Error())
	} else if len(problems) > 0 && result.Status == "passed" {
		result.Status = "failed"
	}
	if len(problems) > 0 {
		result.Error = strings.TrimSpace(result.Error + "\n" + strings.Join(problems, "\n"))
	}
}
