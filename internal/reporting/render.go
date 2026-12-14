package reporting

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"botvane/internal/runner"
)

// Render displays the plan and all available evidence without contacting tgfake.
func Render(report runner.Report) string {
	var output strings.Builder
	fmt.Fprintf(&output, "Сценарий %q — %s\n", report.Name, statusLabel(report.Status))
	if report.StrictAPI {
		fmt.Fprintf(&output, "Строгая проверка Bot API · отказов %d\n", report.APIFailureCount())
	}
	if !report.StartedAt.IsZero() {
		fmt.Fprintf(&output, "Начало — %s\n", report.StartedAt.Format(time.RFC3339Nano))
	}
	if !report.FinishedAt.IsZero() {
		fmt.Fprintf(&output, "Окончание — %s\n", report.FinishedAt.Format(time.RFC3339Nano))
	}
	if report.Error != "" {
		fmt.Fprintf(&output, "Причина — %s\n", report.Error)
	}

	for index, step := range reportSteps(report) {
		fmt.Fprintf(&output, "%d. [%s] %s — %s\n", index+1, step.ID, stepAction(step), statusLabel(step.Status))
		writeDescription(&output, step.Description, "   ")
		if step.Status == "not_run" {
			continue
		}
		writeObservation(&output, step, "   ", true)
	}
	return output.String()
}

func writeDescription(output *strings.Builder, description, indent string) {
	if description != "" {
		fmt.Fprintf(output, "%sОписание — %s\n", indent, strings.ReplaceAll(description, "\n", "\n"+indent))
	}
}

func writeObservation(output *strings.Builder, step runner.StepResult, indent string, includeCall bool) {
	if step.Error != "" {
		fmt.Fprintf(output, "%sПричина — %s\n", indent, step.Error)
	}
	if step.Expected != nil {
		fmt.Fprintf(output, "%sОжидалось — %s\n", indent, formatValue(step.Expected))
	}
	if step.Actual != nil && !step.ObservationMissing {
		fmt.Fprintf(output, "%sПолучено — %s\n", indent, formatValue(step.Actual))
	} else if step.Expected != nil || step.Type == "assert" || (step.Type == "wait_call" && step.Call == nil) {
		fmt.Fprintf(output, "%sПолучено — нет наблюдения\n", indent)
	}
	if includeCall && step.Call != nil {
		call := step.Call
		unsent := call.ResponseUnsent()
		if unsent && call.Status == 0 {
			fmt.Fprintf(output, "%sВызов Bot API — %s (№%d)\n", indent, call.Method, call.Seq)
		} else {
			fmt.Fprintf(output, "%sВызов Bot API — %s (HTTP %d, №%d)\n", indent, call.Method, call.Status, call.Seq)
		}
		fmt.Fprintf(output, "%sПараметры запроса — %s\n", indent, formatValue(call.Params))
		switch {
		case unsent:
			fmt.Fprintf(output, "%sОтвет Bot API — не отправлен\n", indent)
			if len(call.Response) != 0 && string(call.Response) != "null" {
				fmt.Fprintf(output, "%sТело неотправленного ответа — %s\n", indent, formatValue(call.Response))
			}
		case len(call.Response) != 0:
			fmt.Fprintf(output, "%sОтвет Bot API — %s\n", indent, formatValue(call.Response))
		case call.ResponseSent != nil:
			fmt.Fprintf(output, "%sОтвет Bot API — отправлен\n", indent)
		}
	}
}

// reportSteps overlays results on the plan, retaining saved order and legacy
// steps for reports that were written before plan metadata was introduced.
func reportSteps(report runner.Report) []runner.StepResult {
	results := make(map[string]runner.StepResult, len(report.Steps))
	for _, step := range report.Steps {
		results[step.ID] = step
	}
	steps := make([]runner.StepResult, 0, max(len(report.Plan), len(report.Steps)))
	for _, planned := range report.Plan {
		step, executed := results[planned.ID]
		if !executed {
			step = runner.StepResult{ID: planned.ID, Type: planned.Type, Status: "not_run"}
		}
		if step.Action == "" {
			step.Action = planned.Action
		}
		if step.Description == "" {
			step.Description = planned.Description
		}
		steps = append(steps, step)
		delete(results, planned.ID)
	}
	for _, step := range report.Steps {
		if _, remaining := results[step.ID]; remaining {
			steps = append(steps, step)
		}
	}
	return steps
}

func stepAction(step runner.StepResult) string {
	if step.Action != "" {
		return step.Action
	}
	switch step.Type {
	case "inline_query":
		return "Отправить inline-запрос"
	case "choose_inline_result":
		return "Выбрать inline-результат"
	case "replay_callback":
		return "Повторить старый callback"
	case "my_chat_member":
		return "Изменить статус бота"
	case "fixture_event":
		return "Событие стенда"
	case "send_media":
		return "Отправить медиа"
	case "send_message":
		return "Отправить сообщение"
	case "click_button":
		return "Нажать кнопку"
	case "wait_call":
		return "Дождаться вызова Bot API"
	case "assert":
		return "Проверить вызов Bot API"
	default:
		return step.Type
	}
}

func statusLabel(status string) string {
	switch status {
	case "running":
		return "выполняется"
	case "passed":
		return "успешно"
	case "failed":
		return "проверка не пройдена"
	case "error":
		return "ошибка выполнения"
	case "not_run":
		return "не выполнялся"
	case "":
		return "отсутствует"
	default:
		return status
	}
}

func formatValue(value any) string {
	var buffer strings.Builder
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return fmt.Sprintf("%v", value)
	}
	return strings.TrimSuffix(buffer.String(), "\n")
}
