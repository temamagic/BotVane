package runner

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

const scenarioHeader = "schema_version: 2\nname: Parser scenario\nsteps:\n"
const sendStart = "  - {id: start, type: send_message, text: /start}\n"
const waitMenu = "  - {id: menu, type: wait_call, method: sendMessage, save_as: greeting}\n"

func TestParseScenario(t *testing.T) {
	input := scenarioHeader + sendStart + waitMenu + `  - id: click
    type: click_button
    message_ref: greeting
    selector: {callback_data: menu:confirm}
  - id: saved_assertion
    type: assert
    assertion: {kind: text_regex, call_ref: greeting, expected: "^Choose", soft: true}
  - id: callback
    type: wait_call
    method: answerCallbackQuery
    params: {text: Confirmed, callback_query_id: "4242"}
  - id: callback_assertion
    type: assert
    assertion:
      kind: params_equals
      expected: {text: Confirmed}
`
	scenario, err := Parse([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	if scenario.ChatID != defaultChatID || scenario.TimeoutSeconds != defaultTimeoutSeconds || len(scenario.Steps) != 6 {
		t.Fatalf("unexpected scenario: %+v", scenario)
	}
	click, assertion, wait, callbackAssertion := scenario.Steps[2], scenario.Steps[3].Assertion, scenario.Steps[4], scenario.Steps[5].Assertion
	if click.Selector.CallbackData != "menu:confirm" || click.MessageRef != "greeting" {
		t.Fatalf("unexpected inline button step: %+v", click)
	}
	if assertion.CallRef != "greeting" || !assertion.Soft {
		t.Fatalf("unexpected saved assertion: %+v", assertion)
	}
	expected, ok := callbackAssertion.Expected.(map[string]string)
	if wait.Params["callback_query_id"] != "4242" || !ok || expected["text"] != "Confirmed" {
		t.Fatalf("unexpected callback assertion: %+v, %+v", wait, callbackAssertion)
	}
}

func TestParsePreciseJSONExpectations(t *testing.T) {
	large := strings.Repeat("9", 320)
	input := fmt.Sprintf(`schema_version: 2
name: JSON values
chat_id: -1009007199254740993
timeout_seconds: 10
steps:
  - {id: api, type: wait_call, method: sendMessage}
  - id: object
    type: assert
    assertion:
      kind: response_equals
      expected: {integer: 9007199254740993, huge: %s, exponent: 1e500, quoted: "1e500", array: [true, null, .125, 0x10]}
  - id: null_response
    type: assert
    assertion: {kind: response_equals, expected: null}
`, large)
	scenario, err := Parse([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	if scenario.ChatID != -1009007199254740993 || scenario.TimeoutSeconds != 10 {
		t.Fatalf("unexpected config: %+v", scenario)
	}
	actual, err := json.Marshal(scenario.Steps[1].Assertion.Expected)
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf(`{"array":[true,null,0.125,16],"exponent":1e500,"huge":%s,"integer":9007199254740993,"quoted":"1e500"}`, large)
	if string(actual) != want || scenario.Steps[2].Assertion.Expected != nil {
		t.Fatalf("unexpected expectation: %s, %+v", actual, scenario.Steps[2].Assertion)
	}
}

func TestParseButtonSubstringSelector(t *testing.T) {
	for _, key := range []string{"text_contains", "callback_data_contains"} {
		scenario, err := Parse([]byte(scenarioHeader + waitMenu +
			"  - {id: click, type: click_button, selector: {" + key + ": Confirm}}\n"))
		if err != nil {
			t.Fatal(err)
		}
		selector := scenario.Steps[1].Selector
		if selector.TextContains != "Confirm" && selector.CallbackDataContains != "Confirm" {
			t.Fatalf("%s was not preserved: %+v", key, selector)
		}
	}
}

func TestParseRejectsInvalidScenarios(t *testing.T) {
	stepWithAssertion := func(body string) string {
		return scenarioHeader + waitMenu + "  - {id: check, type: assert, assertion: {" + body + "}}\n"
	}
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{"wrong schema", strings.Replace(scenarioHeader, ": 2", ": 1", 1) + sendStart, "schema_version"},
		{"noninteger schema", strings.Replace(scenarioHeader, ": 2", ": '2'", 1) + sendStart, "schema_version"},
		{"empty steps", scenarioHeader + "  []\n", "steps"},
		{"unknown fields", "tag: extra\n" + scenarioHeader + sendStart, "tag"},
		{"duplicate fields", "name: duplicate\n" + scenarioHeader + sendStart, "повторяющийся ключ"},
		{"duplicate step IDs", scenarioHeader + sendStart + sendStart, "идентификатор"},
		{"duplicate saved calls", scenarioHeader + waitMenu + strings.Replace(waitMenu, "id: menu", "id: next", 1), "save_as"},
		{"multiple documents", scenarioHeader + sendStart + "---\n" + scenarioHeader + sendStart, "один документ"},
		{"missing timeout positivity", "timeout_seconds: 0\n" + scenarioHeader + sendStart, "timeout_seconds"},
		{"timeout overflow", "timeout_seconds: 9223372037\n" + scenarioHeader + sendStart, "timeout_seconds"},
		{"chat ID overflow", "chat_id: 9223372036854775808\n" + scenarioHeader + sendStart, "chat_id"},
		{"chat ID zero", "chat_id: 0\n" + scenarioHeader + sendStart, "chat_id"},
		{"incompatible field", scenarioHeader + "  - {id: x, type: send_message, text: hi, params: {}}\n", "params"},
		{"unknown step", scenarioHeader + "  - {id: x, type: read_message}\n", "type"},
		{"nonstring step ID", scenarioHeader + "  - {id: null, type: send_message, text: hi}\n", ".id"},
		{"empty send text", scenarioHeader + "  - {id: x, type: send_message, text: ''}\n", ".text"},
		{"unknown selector field", scenarioHeader + waitMenu + "  - {id: x, type: click_button, selector: {index: 0}}\n", "index"},
		{"missing selector", scenarioHeader + waitMenu + "  - {id: x, type: click_button}\n", "selector"},
		{"two selectors", scenarioHeader + waitMenu + "  - {id: x, type: click_button, selector: {text: x, callback_data: y}}\n", "ровно одно"},
		{"click with no wait", scenarioHeader + sendStart + "  - {id: x, type: click_button, selector: {text: hi}}\n", "wait_call"},
		{"forward message ref", scenarioHeader + "  - {id: x, type: click_button, selector: {text: hi}, message_ref: greeting}\n" + waitMenu, "message_ref"},
		{"implicit assert with no wait in window", scenarioHeader + waitMenu + sendStart + "  - {id: x, type: assert, assertion: {kind: text_equals, expected: hi}}\n", "wait_call"},
		{"unknown call ref", stepWithAssertion("kind: text_equals, call_ref: unknown, expected: hi"), "call_ref"},
		{"invalid regex", stepWithAssertion("kind: text_regex, expected: '['"), "регулярное выражение"},
		{"invalid expected text type", stepWithAssertion("kind: text_equals, expected: false"), "строка"},
		{"numeric wait params", strings.Replace(waitMenu, "save_as: greeting", "params: {chat_id: 4242}", 1), "строка"},
		{"numeric expected params", stepWithAssertion("kind: params_match, expected: {chat_id: 4242}"), "строка"},
		{"missing expected", stepWithAssertion("kind: response_equals"), "expected"},
		{"unsupported assertion", stepWithAssertion("kind: unknown, expected: hi"), "kind"},
		{"unknown assertion field", stepWithAssertion("kind: response_equals, expected: true, extra: true"), "extra"},
		{"quoted soft bool", stepWithAssertion("kind: response_equals, expected: true, soft: 'true'"), "soft"},
		{"nonfinite JSON", stepWithAssertion("kind: response_equals, expected: .inf"), "значение JSON"},
		{"nonstring JSON key", stepWithAssertion("kind: response_equals, expected: {3: message}"), "ключ"},
		{"duplicate JSON key", stepWithAssertion("kind: response_equals, expected: {ok: true, ok: false}"), "повторяющийся ключ"},
		{"oversized YAML", strings.Repeat(" ", MaxScenarioBytes+1), "1 МиБ"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Parse([]byte(tc.input)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want an error containing %q", err, tc.want)
			}
		})
	}
}
