package runner

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestParseScenarioVariables(t *testing.T) {
	input := `schema_version: 2
name: "{{literal_name}}"
variables:
  method: sendMessage
  input: default
  unused: default
steps:
  - id: "{{input}}"
    type: send_message
    description: "Send {{ input }} now"
    text: "{{input}}"
  - id: wait
    type: wait_call
    method: "{{method}}"
    save_as: "{{input}}"
    params: {"{{input}}": "{{ input }}", text: "{{input}}"}
  - id: text
    type: assert
    assertion:
      kind: text_regex
      call_ref: "{{input}}"
      expected: "^{{ input }}$"
  - id: params
    type: assert
    assertion:
      kind: params_match
      expected: {"{{input}}": "{{input}}"}
  - id: response
    type: assert
    assertion:
      kind: response_equals
      expected:
        "{{input}}": {message: ["{{input}}", "{{ external }}", 9007199254740993, true]}
  - id: click
    type: click_button
    message_ref: "{{input}}"
    selector: {callback_data: "{{input}}"}
`
	value := "a+b: [yaml]\n---\nname: {{still_literal}}"
	overrides := map[string]string{"input": value, "external": "123", "unused": ""}
	scenario, err := ParseWithVars([]byte(input), overrides)
	if err != nil {
		t.Fatal(err)
	}
	send, wait, text, params, response, click := scenario.Steps[0], scenario.Steps[1], scenario.Steps[2],
		scenario.Steps[3], scenario.Steps[4], scenario.Steps[5]
	if scenario.Name != "{{literal_name}}" || send.ID != "{{input}}" || send.Description != "Send "+value+" now" || send.Text != value {
		t.Fatalf("unexpected send step: %+v", send)
	}
	if wait.Method != "sendMessage" || wait.SaveAs != "{{input}}" || wait.Params["{{input}}"] != value || wait.Params["text"] != value {
		t.Fatalf("unexpected wait step: %+v", wait)
	}
	if text.Assertion.CallRef != "{{input}}" {
		t.Fatalf("unexpected pattern: %+v", text.Assertion)
	}
	if matches, err := regexp.MatchString(text.Assertion.Expected.(string), value); err != nil || !matches {
		t.Fatalf("regexp literal match: %t, %v", matches, err)
	}
	if got := params.Assertion.Expected.(map[string]string)["{{input}}"]; got != value {
		t.Fatalf("unexpected expected parameter: %q", got)
	}
	body := response.Assertion.Expected.(map[string]any)["{{input}}"].(map[string]any)["message"].([]any)
	if body[0] != value || body[1] != "123" || body[2] != json.Number("9007199254740993") || body[3] != true {
		t.Fatalf("unexpected response expectation: %#v", body)
	}
	if click.MessageRef != "{{input}}" || click.Selector.CallbackData != value {
		t.Fatalf("unexpected click step: %+v", click)
	}
	if scenario.Variables["method"] != "sendMessage" || scenario.Variables["external"] != "123" || len(scenario.Variables) != 4 {
		t.Fatalf("unexpected effective variables: %#v", scenario.Variables)
	}
	scenario.Variables["input"] = "changed"
	if overrides["input"] != value {
		t.Fatal("parser shares the overrides map with its caller")
	}
}

func TestParseForSuiteTracksAcceptedOverrides(t *testing.T) {
	input := "variables: {unused: default, input: default}\n" + scenarioHeader +
		"  - {id: '{{elsewhere}}', type: send_message, text: '{{ input }} {{ external }}'}\n"
	overrides := map[string]string{"input": "local", "external": "supplied", "elsewhere": "another file"}
	scenario, names, err := ParseForSuite([]byte(input), overrides)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(names, []string{"external", "input", "unused"}) || len(scenario.Variables) != 3 {
		t.Fatalf("unexpected suite variables: %v, %#v", names, scenario.Variables)
	}
	if got := scenario.Steps[0]; got.Text != "local supplied" || got.ID != "{{elsewhere}}" {
		t.Fatalf("unexpected resolved step: %+v", got)
	}
	_, _, err = ParseForSuite([]byte(input), map[string]string{"elsewhere": "another file"})
	if err == nil || !strings.Contains(err.Error(), `для переменной "external" не задано значение`) {
		t.Fatalf("missing value diagnostic: %v", err)
	}
}

func TestParseBoundsTotalExpandedText(t *testing.T) {
	const valueBytes = MaxScenarioBytes / 2
	const repetitions = MaxScenarioExpandedBytes / valueBytes / 2
	value := strings.Repeat("x", valueBytes)
	template := strings.Repeat("{{value}}", repetitions)
	input := "variables: {value: " + value + "}\n" + scenarioHeader +
		"  - {id: first, type: send_message, text: '" + template + "'}\n"
	second := "  - {id: second, type: send_message, text: '" + template
	scenario, err := Parse([]byte(input + second + "'}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(scenario.Steps[0].Text)+len(scenario.Steps[1].Text) != MaxScenarioExpandedBytes {
		t.Fatal("expected the exact expansion limit to be accepted")
	}
	_, err = Parse([]byte(input + second + "x'}\n"))
	if err == nil || !strings.Contains(err.Error(), "steps[2] (second).text: суммарный размер строк после подстановки превышает 8 МиБ") {
		t.Fatalf("expansion limit diagnostic: %v", err)
	}
}

func TestParseCountsRegexEscapesTowardExpansionLimit(t *testing.T) {
	input := scenarioHeader + waitMenu +
		"  - {id: check, type: assert, assertion: {kind: text_regex, expected: '^{{value}}$'}}\n"
	_, err := ParseWithVars([]byte(input), map[string]string{"value": strings.Repeat("+", MaxScenarioExpandedBytes/2)})
	if err == nil || !strings.Contains(err.Error(), "assertion.expected: суммарный размер строк после подстановки превышает 8 МиБ") {
		t.Fatalf("regex expansion limit diagnostic: %v", err)
	}
}

func TestRegexVariableKeepsDashLiteralInCharacterClass(t *testing.T) {
	input := scenarioHeader + waitMenu +
		"  - {id: check, type: assert, assertion: {kind: text_regex, expected: '^[{{value}}]$'}}\n"
	scenario, err := ParseWithVars([]byte(input), map[string]string{"value": "a-z"})
	if err != nil {
		t.Fatal(err)
	}
	pattern := regexp.MustCompile(scenario.Steps[1].Assertion.Expected.(string))
	if !pattern.MatchString("-") || pattern.MatchString("m") {
		t.Fatalf("pattern %q treats the substituted dash as a range", pattern)
	}
}

func TestParseUsesDefaultsAndPreservesOrdinaryBraces(t *testing.T) {
	input := "variables: {input: preserved}\n" + scenarioHeader +
		"  - {id: say, type: send_message, text: '{{ input }} {{ invalid-name }} {other}'}\n"
	scenario, err := Parse([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	if scenario.Steps[0].Text != "preserved {{ invalid-name }} {other}" {
		t.Fatalf("unexpected text: %q", scenario.Steps[0].Text)
	}
}

func TestParseRejectsInvalidVariableValues(t *testing.T) {
	sendTemplate := scenarioHeader + "  - {id: say, type: send_message, text: '{{ missing }}'}\n"
	cases := []struct {
		name      string
		input     string
		overrides map[string]string
		want      string
	}{
		{"missing input", sendTemplate, nil, `steps[1] (say).text: для переменной "missing"`},
		{"blank resolved selector", scenarioHeader + waitMenu + "  - {id: tap, type: click_button, selector: {text: '{{value}}'}}\n", map[string]string{"value": " "}, "selector.text: после подстановки"},
		{"invalid default name", "variables: {'bad-name': text}\n" + scenarioHeader + sendStart, nil, `недопустимое имя переменной "bad-name"`},
		{"nonstring default", "variables: {count: 1}\n" + scenarioHeader + sendStart, nil, "variables.count: ожидается строка"},
		{"nonstring description", scenarioHeader + "  - {id: say, type: send_message, text: hi, description: true}\n", nil, "description: ожидается строка"},
		{"unused override", scenarioHeader + sendStart, map[string]string{"zzz": "", "aaa": ""}, `"aaa" не объявлена и не используется`},
		{"invalid override name", scenarioHeader + sendStart, map[string]string{"нельзя": ""}, `недопустимое имя переменной "нельзя"`},
		{"missing expected input", scenarioHeader + waitMenu + "  - {id: check, type: assert, assertion: {kind: response_equals, expected: {nested: ['{{value}}']}}}\n", nil, `expected.nested[1]: для переменной "value"`},
		{"invalid regex after resolving", scenarioHeader + waitMenu + "  - {id: check, type: assert, assertion: {kind: text_regex, expected: '[{{value}}'}}\n", map[string]string{"value": "]"}, "некорректное регулярное выражение"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseWithVars([]byte(tc.input), tc.overrides)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want an error containing %q", err, tc.want)
			}
		})
	}
}
