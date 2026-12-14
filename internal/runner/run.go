package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

const pollInterval = 25 * time.Millisecond

var errWaitTimeout = errors.New("no matching Bot API call before timeout")

type execution struct {
	audit                   *apiAudit
	client                  *simClient
	fixtureEvent            func(context.Context, Step) error
	telegramUpdate          func(context.Context, Step) error
	waitUpdate              func(context.Context, string, string) error
	chatID                  int64
	timeout                 time.Duration
	windowStart             int64
	callbackID              string
	inlineID, inlineMessage string
	inlineChatMessage       int64
	inlineAnswer            *Call
	usedCalls               map[int64]bool
	savedCalls              map[string]*Call
	lastCall                *Call
	lastMessage             int64
}

// StepRun holds one scenario and its observations between steps.
type StepRun struct {
	scenario   *Scenario
	execution  execution
	report     Report
	done       bool
	finishCase func(string) error
}

// NewStepRun prepares a scenario without contacting tgfake.
func NewStepRun(baseURL string, scenario *Scenario) (*StepRun, error) {
	if scenario == nil {
		return nil, errors.New("scenario is required")
	}
	client, err := newSimClient(baseURL)
	if err != nil {
		return nil, err
	}
	run := &StepRun{
		scenario: scenario,
		execution: execution{
			client: client, chatID: scenario.ChatID,
			timeout:     time.Duration(scenario.TimeoutSeconds) * time.Second,
			windowStart: -1, savedCalls: make(map[string]*Call),
		},
		report: Report{Version: ReportVersion, StartedAt: time.Now().UTC(),
			Name: scenario.Name, Plan: Plan(scenario), Status: "passed", Steps: []StepResult{}},
	}
	if len(scenario.Steps) == 0 {
		run.finish()
	}
	return run, nil
}

func (r *StepRun) Report() Report { return r.report }
func (r *StepRun) Done() bool     { return r.done }

func (r *StepRun) finish() {
	if err := r.closeCase(r.report.Status); err != nil {
		r.report.Status = "error"
		r.report.Error = strings.TrimSpace(r.report.Error + " " + err.Error())
	}
	r.done = true
	r.report.FinishedAt = time.Now().UTC()
}

// Next executes at most one step.
func (r *StepRun) Next(ctx context.Context) {
	if r.done {
		return
	}
	index := len(r.report.Steps)
	step, planned := r.scenario.Steps[index], r.report.Plan[index]
	result := StepResult{
		ID: planned.ID, Type: planned.Type, Action: planned.Action,
		Description: planned.Description, Status: "passed",
	}
	err := ctx.Err()
	if err == nil && index == 0 {
		r.finishCase, err = startCase(ctx, r.scenario, &r.execution)
		if err == nil && ctx.Value(strictKey{}) == true {
			r.report.StrictAPI = true
			err = r.execution.startAudit(ctx)
		}
	}
	apiOnly := false
	if err != nil {
		result.Status, result.Error = "error", err.Error()
	} else {
		r.execution.step(ctx, step, &result)
		if r.execution.audit != nil && (step.Type != "assert" || index == len(r.scenario.Steps)-1 || result.Status != "passed") {
			passed := result.Status == "passed"
			r.execution.checkAPI(ctx, &result)
			apiOnly = passed && result.Status == "failed"
		}
	}
	r.report.Steps = append(r.report.Steps, result)
	if result.Status != "passed" {
		if !apiOnly || r.report.Status == "passed" {
			r.report.Status = result.Status
			r.report.Error = fmt.Sprintf("step %q: %s", step.ID, result.Error)
		}
		if !apiOnly && (step.Type != "assert" || !step.Assertion.Soft || result.Status == "error") {
			r.finish()
		}
	}
	if !r.done && len(r.report.Steps) == len(r.scenario.Steps) {
		r.finish()
	}
}

// Run executes a parsed scenario against the tgfake simulation API.
func Run(ctx context.Context, baseURL string, scenario *Scenario) Report {
	startedAt := time.Now().UTC()
	run, err := NewStepRun(baseURL, scenario)
	if err != nil {
		report := Report{Version: ReportVersion, StartedAt: startedAt, FinishedAt: time.Now().UTC(),
			Status: "error", Error: err.Error(), Steps: []StepResult{}}
		if scenario != nil {
			report.Name, report.Plan = scenario.Name, Plan(scenario)
		}
		return report
	}
	for !run.Done() {
		run.Next(ctx)
	}
	return run.Report()
}

func (r *execution) step(ctx context.Context, step Step, result *StepResult) {
	if step.needsAdapter() {
		if r.telegramUpdate == nil {
			setStepError(result, "error", errors.New("для события нужен адаптер с telegram_updates"))
			return
		}
		if err := r.openWindow(ctx); err != nil {
			setStepError(result, "error", err)
			return
		}
		actionCtx, cancel := context.WithTimeout(ctx, r.timeout)
		defer cancel()
		if err := r.telegramUpdate(actionCtx, step); err != nil {
			setStepError(result, "error", err)
		}
		return
	}
	switch step.Type {
	case "inline_query", "choose_inline_result", "send_media":
		r.event(ctx, step, result)
	case "fixture_event":
		if r.fixtureEvent == nil {
			setStepError(result, "error", errors.New("для fixture_event нужен -fixture-url"))
			return
		}
		if err := r.fixtureEvent(ctx, step); err != nil {
			setStepError(result, "error", err)
		}
	case "send_message":
		if err := r.openWindow(ctx); err != nil {
			setStepError(result, "error", err)
			return
		}
		actionCtx, cancel := context.WithTimeout(ctx, r.timeout)
		defer cancel()
		id, err := r.client.sendMessage(actionCtx, r.chatID, step.Text)
		if err == nil && r.waitUpdate != nil {
			err = r.waitUpdate(actionCtx, "message", strconv.FormatInt(id, 10))
		}
		if err != nil {
			setStepError(result, "error", err)
		}
	case "click_button", "replay_callback":
		r.click(ctx, step, result)
	case "wait_call":
		if r.windowStart < 0 {
			if err := r.openWindow(ctx); err != nil {
				setStepError(result, "error", err)
				return
			}
		}
		call, err := r.wait(ctx, step)
		if err != nil {
			status := "error"
			if errors.Is(err, errWaitTimeout) {
				status = "failed"
			}
			expected := map[string]any{"method": step.Method}
			if len(step.Params) > 0 {
				expected["params"] = step.Params
			}
			result.Expected = expected
			setStepError(result, status, err)
			return
		}
		r.lastCall = call
		if strings.EqualFold(call.Method, "answerInlineQuery") {
			r.inlineAnswer = call
		}
		if id := r.messageID(call); id != 0 {
			r.lastMessage = id
		}
		r.usedCalls[call.Seq] = true
		if step.SaveAs != "" {
			r.savedCalls[step.SaveAs] = call
		}
		result.Call = call
	case "assert":
		call := r.lastCall
		if step.Assertion.CallRef != "" {
			call = r.savedCalls[step.Assertion.CallRef]
		}
		result.Call = call
		if err := applyAssertion(step.Assertion, call, result); err != nil {
			setStepError(result, "failed", err)
		}
	default:
		setStepError(result, "error", fmt.Errorf("unknown step type %q", step.Type))
	}
}

func setStepError(result *StepResult, status string, err error) {
	result.Status = status
	result.Error = err.Error()
}

// openWindow captures the cursor before injection, since a bot can reply
// before tgfake writes the simulation response.
func (r *execution) openWindow(ctx context.Context) error {
	cursorCtx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	cursor, err := r.client.cursor(cursorCtx)
	if err != nil {
		return err
	}
	r.resetWindow(cursor)
	return nil
}

func (r *execution) resetWindow(cursor int64) {
	r.windowStart = cursor
	r.inlineChatMessage = 0
	r.callbackID = ""
	r.inlineID, r.inlineMessage, r.inlineAnswer = "", "", nil
	r.lastCall = nil
	r.lastMessage = 0
	r.usedCalls = make(map[int64]bool)
}

func (r *execution) click(ctx context.Context, step Step, result *StepResult) {
	messageID := r.lastMessage
	if step.MessageRef != "" {
		messageID = r.messageID(r.savedCalls[step.MessageRef])
	}
	if messageID == 0 {
		setStepError(result, "failed", errors.New("no message in the scenario chat selected for button tap"))
		return
	}

	chatCtx, cancel := context.WithTimeout(ctx, r.timeout)
	messages, err := r.client.chat(chatCtx, r.chatID)
	cancel()
	if err != nil {
		setStepError(result, "error", err)
		return
	}
	inline := r.inlineMessage != "" && messageID == r.inlineChatMessage
	var data string
	if step.Type == "replay_callback" {
		if !slices.ContainsFunc(messages, func(m chatMessage) bool { return m.MessageID == messageID && m.From == "bot" && !m.Deleted }) {
			setStepError(result, "failed", errors.New("для повтора нужна доступная карточка бота в этом чате"))
			return
		}
		data = step.CallbackData
	} else {
		data, err = selectedButton(messages, messageID, step.Selector, inline)
	}
	if err != nil {
		setStepError(result, "failed", err)
		return
	}

	inlineID := r.inlineMessage
	if err := r.openWindow(ctx); err != nil {
		setStepError(result, "error", err)
		return
	}
	if inline {
		r.inlineMessage, r.inlineChatMessage, r.lastMessage = inlineID, messageID, messageID
	}
	tapCtx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	r.callbackID, err = r.client.tapButton(tapCtx, r.chatID, messageID, data)
	if err == nil && r.waitUpdate != nil {
		err = r.waitUpdate(tapCtx, "callback_query", r.callbackID)
	}
	if err != nil {
		setStepError(result, "error", err)
	}
}

func (r *execution) messageID(call *Call) int64 {
	if call != nil && r.inlineMessage != "" && call.Params["inline_message_id"] == r.inlineMessage {
		return r.inlineChatMessage
	}
	if !call.responseAvailable() {
		return 0
	}
	var response struct {
		OK     bool `json:"ok"`
		Result struct {
			MessageID int64 `json:"message_id"`
			Chat      struct {
				ID int64 `json:"id"`
			} `json:"chat"`
		} `json:"result"`
	}
	if err := json.Unmarshal(call.Response, &response); err != nil ||
		!response.OK || response.Result.Chat.ID != r.chatID || response.Result.MessageID <= 0 {
		return 0
	}
	return response.Result.MessageID
}

func buttonData(messages []chatMessage, id int64, selector Selector) (string, error) {
	return selectedButton(messages, id, selector, false)
}

// tgfake records a chosen inline result as the user's own message.
func selectedButton(messages []chatMessage, id int64, selector Selector, inline bool) (string, error) {
	for _, message := range messages {
		if message.MessageID != id || message.Deleted || (message.From != "bot" && !(inline && message.From == "user")) {
			continue
		}
		var data string
		for _, row := range message.Keyboard {
			for _, button := range row {
				if button.CallbackData == "" {
					continue
				}
				if selector.Text != "" && button.Text != selector.Text ||
					selector.CallbackData != "" && button.CallbackData != selector.CallbackData ||
					selector.TextContains != "" && !strings.Contains(button.Text, selector.TextContains) ||
					selector.CallbackDataContains != "" && !strings.Contains(button.CallbackData, selector.CallbackDataContains) {
					continue
				}
				if data != "" {
					return "", fmt.Errorf("button selector is ambiguous on message %d", id)
				}
				data = button.CallbackData
			}
		}
		if data == "" {
			return "", fmt.Errorf("no inline callback button matches the selector on message %d", id)
		}
		return data, nil
	}
	return "", fmt.Errorf("bot message %d no longer exists in the chat", id)
}

func (r *execution) wait(ctx context.Context, step Step) (*Call, error) {
	waitCtx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	// Keep the scan cursor local to this wait. A later wait can match something
	// that this step skipped, even when both calls arrived in the same poll.
	since := r.windowStart
	polled := false
poll:
	for {
		calls, err := r.client.calls(waitCtx, step.Method, since)
		if err != nil {
			if polled && waitCtx.Err() == context.DeadlineExceeded && errors.Is(err, context.DeadlineExceeded) {
				break
			}
			return nil, err
		}
		polled = true
		if waitCtx.Err() != nil {
			break
		}
		for _, call := range calls {
			if call.Seq <= since {
				continue
			}
			since = call.Seq
			if !r.usedCalls[call.Seq] && r.matches(step, call) {
				if waitCtx.Err() != nil {
					break poll
				}
				return &call, nil
			}
		}
		select {
		case <-waitCtx.Done():
			break poll
		case <-ticker.C:
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("%w for %s", errWaitTimeout, step.Method)
}

func (r *execution) matches(step Step, call Call) bool {
	if !strings.EqualFold(call.Method, step.Method) {
		return false
	}
	if rawChatID, exists := call.Params["chat_id"]; exists {
		chatID, err := strconv.ParseInt(strings.TrimSpace(rawChatID), 10, 64)
		if err != nil || chatID != r.chatID {
			return false
		}
	}
	if strings.EqualFold(call.Method, "answerInlineQuery") && (r.inlineID == "" || call.Params["inline_query_id"] != r.inlineID) {
		return false
	}
	if id, ok := call.Params["inline_message_id"]; ok && (id == "" || id != r.inlineMessage) {
		return false
	}
	if strings.EqualFold(call.Method, "answerCallbackQuery") &&
		(r.callbackID == "" || call.Params["callback_query_id"] != r.callbackID) {
		return false
	}
	for key, expected := range step.Params {
		if actual, exists := call.Params[key]; !exists || actual != expected {
			return false
		}
	}
	return true
}
