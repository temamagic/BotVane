package runner

import (
	"strings"
	"testing"
)

func TestDescribeResolvedPlanAndEarlyError(t *testing.T) {
	scenario := &Scenario{
		Name: "Меню", ChatID: 42, TimeoutSeconds: 5,
		Steps: []Step{
			{ID: "send", Type: "send_message", Text: "/start", Description: "Открыть меню"},
			{ID: "wait", Type: "wait_call", Method: "sendMessage", Params: map[string]string{"text": "Подтвердите"}, SaveAs: "menu"},
			{ID: "click", Type: "click_button", MessageRef: "menu", Selector: Selector{CallbackData: "confirm"}},
			{ID: "check", Type: "assert", Assertion: Assertion{Kind: "text_regex", CallRef: "menu", Expected: "^Подтвердите$", Soft: true}},
		},
	}

	output := Describe(scenario)
	for _, fragment := range []string{
		`Сценарий "Меню" (чат 42, тайм-аут 5 с)`,
		"1. [send] Отправить сообщение \"/start\"", "Открыть меню",
		"2. [wait] Дождаться вызова Bot API sendMessage", `{"text":"Подтвердите"}`, `под именем "menu"`,
		`3. [click] Нажать кнопку с callback_data "confirm" в сообщении из вызова "menu"`,
		`текст вызова "menu" соответствует регулярному выражению "^Подтвердите$" (text_regex)`,
		"Продолжить при несовпадении",
	} {
		if !strings.Contains(output, fragment) {
			t.Errorf("description misses %q\n%s", fragment, output)
		}
	}
	report := Run(t.Context(), "", scenario)
	if report.Status != "error" || len(report.Steps) != 0 || len(report.Plan) != len(scenario.Steps) {
		t.Fatalf("early transport error did not retain the plan: %+v", report)
	}
	if report.Version != ReportVersion || report.StartedAt.IsZero() || report.FinishedAt.Before(report.StartedAt) {
		t.Fatalf("missing report metadata: %+v", report)
	}
}
