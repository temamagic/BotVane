package runner

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestApplyAssertion(t *testing.T) {
	tests := []struct {
		name        string
		assertion   Assertion
		call        Call
		wantActual  string
		wantFailure bool
	}{
		{
			name:      "response text takes precedence",
			assertion: Assertion{Kind: "text_equals", Expected: "Edited"},
			call: Call{
				Params:   map[string]string{"text": "Draft"},
				Response: json.RawMessage(`{"ok":true,"result":{"text":"Edited"}}`),
			},
			wantActual: `"Edited"`,
		},
		{
			name:        "rejected send did not deliver message text",
			assertion:   Assertion{Kind: "text_equals", Expected: "hello"},
			call:        Call{Params: map[string]string{"text": "hello"}, Response: json.RawMessage(`{"ok":false,"error_code":400}`)},
			wantActual:  `null`,
			wantFailure: true,
		},
		{
			name:       "callback text falls back to request",
			assertion:  Assertion{Kind: "text_regex", Expected: "^Confirm"},
			call:       Call{Params: map[string]string{"text": "Confirmed"}, Response: json.RawMessage(`{"ok":true,"result":true}`)},
			wantActual: `"Confirmed"`,
		},
		{
			name:       "inline button matches exact visible label",
			assertion:  Assertion{Kind: "button_text", Expected: "Rugscan "},
			call:       Call{Response: json.RawMessage(`{"ok":true,"result":{"reply_markup":{"inline_keyboard":[[{"text":"Rugscan ","callback_data":"toggle"},{"text":"Back","url":"https://example.test"}]]}}}`)},
			wantActual: `["Rugscan ","Back"]`,
		},
		{
			name:        "inline button does not match callback or partial label",
			assertion:   Assertion{Kind: "button_text", Expected: "Rugscan"},
			call:        Call{Response: json.RawMessage(`{"ok":true,"result":{"reply_markup":{"inline_keyboard":[[{"text":"Rugscan ✅","callback_data":"Rugscan"}]]}}}`)},
			wantActual:  `["Rugscan ✅"]`,
			wantFailure: true,
		},
		{
			name:       "inline link matches by caption regardless of row",
			assertion:  Assertion{Kind: "button_urls", Expected: map[string]string{"Card": "https://example.test/card"}},
			call:       Call{Response: json.RawMessage(`{"ok":true,"result":{"reply_markup":{"inline_keyboard":[[{"text":"Back","callback_data":"back"}],[{"text":"Card","url":"https://example.test/card"}]]}}}`)},
			wantActual: `{"Back":[""],"Card":["https://example.test/card"]}`,
		},
		{
			name:        "matching caption with the wrong destination fails",
			assertion:   Assertion{Kind: "button_urls", Expected: map[string]string{"Card": "https://example.test/card"}},
			call:        Call{Response: json.RawMessage(`{"ok":true,"result":{"reply_markup":{"inline_keyboard":[[{"text":"Card","url":"https://example.test/other"}]]}}}`)},
			wantActual:  `{"Card":["https://example.test/other"]}`,
			wantFailure: true,
		},
		{
			name:       "parameter subset keeps string values",
			assertion:  Assertion{Kind: "params_match", Expected: map[string]string{"chat_id": "42"}},
			call:       Call{Params: map[string]string{"chat_id": "42", "text": "hello"}},
			wantActual: `{"chat_id":"42","text":"hello"}`,
		},
		{
			name:        "parameter equality rejects extra fields",
			assertion:   Assertion{Kind: "params_equals", Expected: map[string]string{"chat_id": "42"}},
			call:        Call{Params: map[string]string{"chat_id": "42", "text": "hello"}},
			wantActual:  `{"chat_id":"42","text":"hello"}`,
			wantFailure: true,
		},
		{
			name: "nested object subset inside arrays",
			assertion: Assertion{
				Kind:     "response_contains",
				Expected: json.RawMessage(`{"result":[{"text":"Confirm"}]}`),
			},
			call:       Call{Response: json.RawMessage(`{"ok":true,"result":[{"text":"Confirm","callback_data":"confirm"}]}`)},
			wantActual: `{"ok":true,"result":[{"callback_data":"confirm","text":"Confirm"}]}`,
		},
		{
			name:        "array subset requires same length",
			assertion:   Assertion{Kind: "response_contains", Expected: json.RawMessage(`[1]`)},
			call:        Call{Response: json.RawMessage(`[1,2]`)},
			wantActual:  `[1,2]`,
			wantFailure: true,
		},
		{
			name:        "array subset requires same order",
			assertion:   Assertion{Kind: "response_contains", Expected: json.RawMessage(`[2,1]`)},
			call:        Call{Response: json.RawMessage(`[1,2]`)},
			wantActual:  `[1,2]`,
			wantFailure: true,
		},
		{
			name:       "numeric equality ignores spelling",
			assertion:  Assertion{Kind: "response_equals", Expected: json.RawMessage(`[90071992547409930e-1,-0,10e999999999]`)},
			call:       Call{Response: json.RawMessage(`[9007199254740993,0.0,1e1000000000]`)},
			wantActual: `[9007199254740993,0.0,1e1000000000]`,
		},
		{
			name:        "large integer mismatch preserves precision",
			assertion:   Assertion{Kind: "response_equals", Expected: json.Number("9007199254740993")},
			call:        Call{Response: json.RawMessage(`9007199254740992`)},
			wantActual:  `9007199254740992`,
			wantFailure: true,
		},
		{
			name:       "null is present as report evidence",
			assertion:  Assertion{Kind: "response_equals"},
			call:       Call{Response: json.RawMessage(`null`)},
			wantActual: `null`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var result StepResult
			err := applyAssertion(tt.assertion, &tt.call, &result)
			if (err != nil) != tt.wantFailure {
				t.Fatalf("assertion error = %v, want failure %t", err, tt.wantFailure)
			}
			if err != nil && (!strings.Contains(err.Error(), "expected") || !strings.Contains(err.Error(), "got")) {
				t.Errorf("missing comparison evidence in %q", err)
			}
			actual, marshalErr := json.Marshal(result.Actual)
			if marshalErr != nil || string(actual) != tt.wantActual {
				t.Errorf("actual report value = %s (%v), want %s", actual, marshalErr, tt.wantActual)
			}
			if result.Expected == nil || result.Actual == nil {
				t.Errorf("missing report evidence: %+v", result)
			}
		})
	}
}

func TestUnsentResponseHasNoResponseOrTextEvidence(t *testing.T) {
	for _, test := range []struct {
		callJSON  string
		assertion Assertion
	}{
		{`{"status":0,"response_sent":false,"response":null}`, Assertion{Kind: "response_equals"}},
		{`{"status":200,"response_sent":false,"response":{"ok":true,"result":{"text":"Hello"}}}`, Assertion{Kind: "text_equals", Expected: "Hello"}},
	} {
		var call Call
		if err := json.Unmarshal([]byte(test.callJSON), &call); err != nil {
			t.Fatal(err)
		}
		var result StepResult
		if err := applyAssertion(test.assertion, &call, &result); err == nil || !result.ObservationMissing {
			t.Fatalf("%s accepted an unsent response: %+v, %v", test.assertion.Kind, result, err)
		}
	}
}

func TestNegativeAssertionsRequireEvidence(t *testing.T) {
	menu := Call{Response: json.RawMessage(`{"ok":true,"result":{"text":"Available","reply_markup":{"inline_keyboard":[[{"text":"Back"}]]}}}`)}
	for _, test := range []struct{ kind, present, absent string }{
		{"button_absent", "Back", "Buy"},
		{"text_not_contains", "Avail", "hidden"},
	} {
		for _, tc := range []struct {
			call     Call
			expected string
			pass     bool
		}{
			{menu, test.absent, true}, {menu, test.present, false},
			{Call{Response: json.RawMessage(`{"ok":true,"result":{}}`)}, test.absent, false},
			{Call{Response: json.RawMessage(`{"ok":false}`)}, test.absent, false},
		} {
			err := applyAssertion(Assertion{Kind: test.kind, Expected: tc.expected}, &tc.call, &StepResult{})
			if (err == nil) != tc.pass {
				t.Errorf("%s %q pass=%v, got %v", test.kind, tc.expected, tc.pass, err)
			}
		}
	}
}

func TestParamsContains(t *testing.T) {
	a := Assertion{Kind: "params_contains", Expected: map[string]string{"preview": "&period=1h&"}}
	for _, s := range []string{"url&period=1h&ts=1", "url&period=30m&ts=1", ""} {
		err := applyAssertion(a, &Call{Params: map[string]string{"preview": s, "other": "&period=1h&"}}, &StepResult{})
		if (err == nil) != (s == "url&period=1h&ts=1") {
			t.Errorf("%q: %v", s, err)
		}
	}
}
