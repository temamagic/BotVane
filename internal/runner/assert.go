package runner

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strings"
)

func applyAssertion(assertion Assertion, call *Call, result *StepResult) error {
	result.Expected = assertionEvidence(assertion.Expected)
	result.Actual = assertionEvidence(nil)
	result.ObservationMissing = true
	if call == nil {
		return fmt.Errorf("%s requires an observed call", assertion.Kind)
	}

	var matches bool
	switch assertion.Kind {
	case "text_equals", "text_contains", "text_not_contains", "text_regex":
		expected, ok := assertion.Expected.(string)
		if !ok {
			return fmt.Errorf("%s requires a string expectation", assertion.Kind)
		}
		actual, present := callText(call)
		if !present {
			return fmt.Errorf("%s expected %q, got no text in %s", assertion.Kind, expected, call.Method)
		}
		result.Actual = actual
		result.ObservationMissing = false
		switch assertion.Kind {
		case "text_equals":
			matches = actual == expected
		case "text_contains":
			matches = strings.Contains(actual, expected)
		case "text_not_contains":
			matches = !strings.Contains(actual, expected)
		case "text_regex":
			var err error
			matches, err = regexp.MatchString(expected, actual)
			if err != nil {
				return fmt.Errorf("invalid text_regex: %w", err)
			}
		}
	case "button_text", "button_absent":
		expected, ok := assertion.Expected.(string)
		if !ok {
			return fmt.Errorf("%s requires a string expectation", assertion.Kind)
		}
		buttons, present := callInlineButtons(call)
		if !present {
			return fmt.Errorf("%s expected %q, got no inline keyboard in %s", assertion.Kind, expected, call.Method)
		}
		labels := make([]string, 0, len(buttons))
		for _, button := range buttons {
			labels = append(labels, button.Text)
		}
		result.Actual = labels
		result.ObservationMissing = false
		matches = slices.Contains(labels, expected)
		if assertion.Kind == "button_absent" {
			matches = !matches
		}
	case "button_urls":
		expected, ok := assertion.Expected.(map[string]string)
		if !ok || len(expected) == 0 {
			return fmt.Errorf("button_urls requires a nonempty map of button labels to URLs")
		}
		buttons, present := callInlineButtons(call)
		if !present {
			return fmt.Errorf("button_urls got no inline keyboard in %s", call.Method)
		}
		actual := make(map[string][]string)
		for _, button := range buttons {
			actual[button.Text] = append(actual[button.Text], button.URL)
		}
		result.Actual = actual
		result.ObservationMissing = false
		matches = true
		for label, url := range expected {
			if url == "" || !slices.Equal(actual[label], []string{url}) {
				matches = false
				break
			}
		}
	case "params_contains":
		expected, ok := assertion.Expected.(map[string]string)
		if !ok || len(expected) == 0 {
			return fmt.Errorf("params_contains requires a nonempty string map")
		}
		actual := map[string]string{}
		matches = true
		for key, part := range expected {
			if value, exists := call.Params[key]; exists {
				actual[key] = value
			}
			if part == "" || !strings.Contains(call.Params[key], part) {
				matches = false
			}
		}
		result.Actual = actual
		result.ObservationMissing = len(actual) == 0
	case "params_match", "params_equals", "response_contains", "response_equals":
		var raw []byte
		var subset bool
		switch assertion.Kind {
		case "params_match", "params_equals":
			params := call.Params
			if params == nil {
				params = map[string]string{}
			}
			// The outbox parameter map contains only string keys and values.
			raw, _ = json.Marshal(params)
			subset = assertion.Kind == "params_match"
		case "response_contains", "response_equals":
			if !call.responseAvailable() {
				return fmt.Errorf("%s expected %s, got no response from %s", assertion.Kind, describeValue(assertion.Expected), call.Method)
			}
			raw = call.Response
			subset = assertion.Kind == "response_contains"
		}

		actual, err := decodeAssertionJSON(raw)
		if err != nil {
			return fmt.Errorf("%s cannot read %s output: %w", assertion.Kind, call.Method, err)
		}
		result.Actual = assertionEvidence(actual)
		result.ObservationMissing = false
		expectedJSON, err := json.Marshal(assertion.Expected)
		if err != nil {
			return fmt.Errorf("%s cannot encode expectation: %w", assertion.Kind, err)
		}
		expected, err := decodeAssertionJSON(expectedJSON)
		if err != nil {
			return fmt.Errorf("%s cannot read expectation: %w", assertion.Kind, err)
		}
		matches = compareAssertionJSON(expected, actual, subset)
	default:
		return fmt.Errorf("unknown assertion kind %q", assertion.Kind)
	}
	if matches {
		return nil
	}
	expectedJSON, _ := json.Marshal(result.Expected)
	actualJSON, _ := json.Marshal(result.Actual)
	return fmt.Errorf("%s mismatch: expected %s, got %s", assertion.Kind, expectedJSON, actualJSON)
}

func callText(call *Call) (string, bool) {
	if !call.responseAvailable() {
		return "", false
	}
	var response struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(call.Response, &response); err != nil || !response.OK {
		return "", false
	}
	// Telegram acknowledges a callback with a boolean, while the callback
	// notification text is available only in the accepted request.
	if string(response.Result) == "true" {
		text, present := call.Params["text"]
		return text, present
	}
	var message struct {
		Text *string `json:"text"`
	}
	if err := json.Unmarshal(response.Result, &message); err != nil || message.Text == nil {
		return "", false
	}
	return *message.Text, true
}

type observedButton struct {
	Text string `json:"text"`
	URL  string `json:"url"`
}

func callInlineButtons(call *Call) ([]observedButton, bool) {
	if !call.responseAvailable() {
		return nil, false
	}
	type markup struct {
		Keyboard [][]observedButton `json:"inline_keyboard"`
	}
	var response struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(call.Response, &response); err != nil || !response.OK {
		return nil, false
	}
	var message struct {
		ReplyMarkup markup `json:"reply_markup"`
	}
	if string(response.Result) == "true" && call.Params["inline_message_id"] != "" && strings.HasPrefix(call.Method, "editMessage") {
		// Telegram confirms an inline edit with true, without a Message.
		if json.Unmarshal([]byte(call.Params["reply_markup"]), &message.ReplyMarkup) != nil {
			return nil, false
		}
	} else if json.Unmarshal(response.Result, &message) != nil {
		return nil, false
	}
	if message.ReplyMarkup.Keyboard == nil {
		return nil, false
	}
	var buttons []observedButton
	for _, row := range message.ReplyMarkup.Keyboard {
		buttons = append(buttons, row...)
	}
	return buttons, true
}

func assertionEvidence(value any) any {
	if value == nil {
		// Preserve explicit JSON null in reports whose evidence fields use omitempty.
		return json.RawMessage("null")
	}
	return value
}

func decodeAssertionJSON(raw []byte) (any, error) {
	if !json.Valid(raw) {
		return nil, fmt.Errorf("expected a JSON value")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	err := decoder.Decode(&value)
	return value, err
}

// EqualJSON compares complete JSON values without rounding numbers.
func EqualJSON(left, right []byte) bool {
	expected, err := decodeAssertionJSON(left)
	if err != nil {
		return false
	}
	actual, err := decodeAssertionJSON(right)
	return err == nil && compareAssertionJSON(expected, actual, false)
}

func compareAssertionJSON(expected, actual any, subset bool) bool {
	switch expected := expected.(type) {
	case map[string]any:
		object, ok := actual.(map[string]any)
		if !ok || (!subset && len(expected) != len(object)) {
			return false
		}
		for key, value := range expected {
			observed, found := object[key]
			if !found || !compareAssertionJSON(value, observed, subset) {
				return false
			}
		}
		return true
	case []any:
		array, ok := actual.([]any)
		if !ok || len(expected) != len(array) {
			return false
		}
		for index, value := range expected {
			if !compareAssertionJSON(value, array[index], subset) {
				return false
			}
		}
		return true
	case json.Number:
		number, ok := actual.(json.Number)
		if !ok || expected == number {
			return ok
		}
		expectedDigits, expectedExponent := decimalParts(expected)
		actualDigits, actualExponent := decimalParts(number)
		return expectedDigits == actualDigits && expectedExponent.Cmp(actualExponent) == 0
	default:
		return expected == actual
	}
}

// decimalParts represents a valid JSON number as signed digits times a power of
// ten. Keeping the exponent separate avoids expanding numbers such as 1e1000000.
func decimalParts(number json.Number) (string, *big.Int) {
	mantissa := number.String()
	exponent := new(big.Int)
	if index := strings.IndexAny(mantissa, "eE"); index >= 0 {
		exponent.SetString(mantissa[index+1:], 10)
		mantissa = mantissa[:index]
	}
	mantissa, negative := strings.CutPrefix(mantissa, "-")
	integer, fraction, _ := strings.Cut(mantissa, ".")
	digits := strings.TrimLeft(integer+fraction, "0")
	if digits == "" {
		return "0", exponent.SetInt64(0)
	}
	significand := strings.TrimRight(digits, "0")
	exponent.Add(exponent, big.NewInt(int64(len(digits)-len(significand)-len(fraction))))
	if negative {
		significand = "-" + significand
	}
	return significand, exponent
}
