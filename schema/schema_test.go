package schema

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestScenarioSchema(t *testing.T) {
	cases := []struct {
		name  string
		props string
		step  string
		valid bool
	}{
		{"valid template", `"chat_id": 9223372036854775807, "variables": {"_KEY_2": ""},`, `"type": "send_message", "text": "{{_KEY_2}}", "description": ""`, true},
		{"valid huge response expectation", "", `"type": "assert", "assertion": {"kind": "response_equals", "expected": [1e500, true, null]}`, true},
		{"valid null response expectation", "", `"type": "assert", "assertion": {"kind": "response_equals", "expected": null}`, true},
		{"chat overflow", `"chat_id": 9223372036854775808,`, `"type": "wait_call", "method": "sendMessage"`, false},
		{"wrong variable identifier", `"variables": {"invalid-key": "x"},`, `"type": "wait_call", "method": "sendMessage"`, false},
		{"nonstring variable", `"variables": {"key": 7},`, `"type": "wait_call", "method": "sendMessage"`, false},
		{"incompatible field", "", `"type": "click_button", "selector": {"text": "Hi"}, "text": "Hi"`, false},
		{"ambiguous selector", "", `"type": "click_button", "selector": {"text": "Hi", "callback_data": "ok"}`, false},
		{"blank send text", "", `"type": "send_message", "text": "\u2002\u00a0"`, false},
		{"nonstring params", "", `"type": "wait_call", "method": "sendMessage", "params": {"chat_id": 5}`, false},
		{"missing expected", "", `"type": "assert", "assertion": {"kind": "response_equals"}`, false},
		{"bad text assertion expected", "", `"type": "assert", "assertion": {"kind": "text_equals", "expected": 7}`, false},
		{"bad params assertion expected", "", `"type": "assert", "assertion": {"kind": "params_match", "expected": {"chat_id": 5}}`, false},
		{"bad soft", "", `"type": "assert", "assertion": {"kind": "response_equals", "soft": "true", "expected": true}`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			input := `{"schema_version": 2, "name": "Scenario", ` + tc.props + ` "steps": [{"id": "test", ` + tc.step + `}]}`
			decoder := json.NewDecoder(strings.NewReader(input))
			decoder.UseNumber()
			var document any
			if err := decoder.Decode(&document); err != nil {
				t.Fatal(err)
			}
			if err := Validate(document); (err == nil) != tc.valid {
				t.Fatalf("Validate() = %v, valid = %t", err, tc.valid)
			}
		})
	}
}
