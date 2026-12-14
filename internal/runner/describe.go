package runner

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Plan describes the actions of a resolved scenario without contacting tgfake.
func Plan(scenario *Scenario) []PlannedStep {
	if scenario == nil {
		return nil
	}
	plan := make([]PlannedStep, 0, len(scenario.Steps))
	for _, step := range scenario.Steps {
		plan = append(plan, PlannedStep{
			ID: step.ID, Type: step.Type, Action: describeStep(step), Description: step.Description,
		})
	}
	return plan
}

// Describe prints a resolved scenario in execution order.
func Describe(scenario *Scenario) string {
	if scenario == nil {
		return ""
	}
	var output strings.Builder
	fmt.Fprintf(&output, "Сценарий %q (чат %d, тайм-аут %d с)\n", scenario.Name, scenario.ChatID, scenario.TimeoutSeconds)
	if scenario.Description != "" {
		fmt.Fprintf(&output, "%s\n\n", scenario.Description)
	}
	for index, step := range Plan(scenario) {
		fmt.Fprintf(&output, "%d. [%s] %s\n", index+1, step.ID, step.Action)
		if step.Description != "" {
			fmt.Fprintf(&output, "   Описание — %s\n", strings.ReplaceAll(step.Description, "\n", "\n   "))
		}
	}
	return output.String()
}

func describeStep(step Step) string {
	switch step.Type {
	case "inline_query":
		return fmt.Sprintf("Отправить inline-запрос %q (%s).", step.Query, step.ChatType)
	case "choose_inline_result":
		if step.Title != "" {
			return fmt.Sprintf("Выбрать inline-результат с заголовком %q.", step.Title)
		}
		return fmt.Sprintf("Выбрать inline-результат с ID %q.", step.ResultID)
	case "fixture_event":
		return fmt.Sprintf("Событие стенда %q %s", step.Event, describeValue(step.Params))
	case "send_media":
		return fmt.Sprintf("Отправить %s %q с подписью %q.", step.MediaType, step.FileName, step.Caption)
	case "replay_callback":
		return fmt.Sprintf("Повторить callback %q на сообщении %q.", step.CallbackData, step.MessageRef)
	case "my_chat_member":
		if step.MemberStatus == "kicked" {
			return "Заблокировать бота в личном чате."
		}
		return "Разблокировать бота в личном чате."
	case "send_message":
		if len(step.Entities) > 0 {
			return fmt.Sprintf("Отправить сообщение %q с разметкой %s.", step.Text, describeValue(step.Entities))
		}
		return fmt.Sprintf("Отправить сообщение %q.", step.Text)
	case "click_button":
		source := "последнем сообщении бота в текущем окне"
		if step.MessageRef != "" {
			source = fmt.Sprintf("сообщении из вызова %q", step.MessageRef)
		}
		switch {
		case step.Selector.Text != "":
			return fmt.Sprintf("Нажать кнопку с текстом %q в %s.", step.Selector.Text, source)
		case step.Selector.TextContains != "":
			return fmt.Sprintf("Нажать кнопку, текст которой содержит %q, в %s.", step.Selector.TextContains, source)
		case step.Selector.CallbackDataContains != "":
			return fmt.Sprintf("Нажать кнопку, callback_data которой содержит %q, в %s.", step.Selector.CallbackDataContains, source)
		default:
			return fmt.Sprintf("Нажать кнопку с callback_data %q в %s.", step.Selector.CallbackData, source)
		}
	case "wait_call":
		action := fmt.Sprintf("Дождаться вызова Bot API %s", step.Method)
		if len(step.Params) > 0 {
			action += " с фильтрами " + describeValue(step.Params)
		}
		if step.SaveAs != "" {
			action += fmt.Sprintf(" и сохранить его под именем %q", step.SaveAs)
		}
		return action + "."
	case "assert":
		return describeAssertion(step.Assertion)
	default:
		return fmt.Sprintf("Выполнить шаг типа %q.", step.Type)
	}
}

func describeAssertion(assertion Assertion) string {
	source := "последнего вызова в текущем окне"
	if assertion.CallRef != "" {
		source = fmt.Sprintf("вызова %q", assertion.CallRef)
	}
	var operation string
	switch assertion.Kind {
	case "text_equals":
		operation = fmt.Sprintf("текст %s равен", source)
	case "text_contains":
		operation = fmt.Sprintf("текст %s содержит", source)
	case "text_not_contains":
		operation = fmt.Sprintf("текст %s не содержит", source)
	case "button_absent":
		operation = fmt.Sprintf("в inline-клавиатуре %s нет кнопки с текстом", source)
	case "text_regex":
		operation = fmt.Sprintf("текст %s соответствует регулярному выражению", source)
	case "button_text":
		operation = fmt.Sprintf("inline-клавиатура %s содержит кнопку с текстом", source)
	case "button_urls":
		operation = fmt.Sprintf("inline-кнопки %s имеют указанные подписи и URL", source)
	case "params_contains":
		operation = fmt.Sprintf("параметры %s содержат фрагменты", source)
	case "params_match":
		operation = fmt.Sprintf("параметры %s включают", source)
	case "params_equals":
		operation = fmt.Sprintf("параметры %s полностью совпадают с", source)
	case "response_contains":
		operation = fmt.Sprintf("JSON-ответ %s содержит", source)
	case "response_equals":
		operation = fmt.Sprintf("JSON-ответ %s полностью совпадает с", source)
	default:
		operation = fmt.Sprintf("для %s выполняется условие", source)
	}
	action := fmt.Sprintf("Проверить, что %s %s (%s).", operation, describeValue(assertion.Expected), assertion.Kind)
	if assertion.Soft {
		action += " Продолжить при несовпадении."
	}
	return action
}

func describeValue(value any) string {
	var output strings.Builder
	encoder := json.NewEncoder(&output)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return fmt.Sprintf("%v", value)
	}
	return strings.TrimSuffix(output.String(), "\n")
}
