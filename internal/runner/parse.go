package runner

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"botvane/schema"

	"go.yaml.in/yaml/v3"
)

// MaxScenarioBytes is the largest YAML document this runner accepts.
const MaxScenarioBytes = 1 << 20

const (
	defaultChatID         = 4242
	defaultTimeoutSeconds = 5
	maxTimeoutSeconds     = math.MaxInt64 / int64(time.Second)
)

// Parse validates one YAML document before a scenario can execute.
func Parse(data []byte) (*Scenario, error) {
	return ParseWithVars(data, nil)
}

// ParseWithVars validates one YAML document and resolves its string variables before execution.
func ParseWithVars(data []byte, overrides map[string]string) (*Scenario, error) {
	return parseWithVars(data, overrides, false)
}

// ParseForSuite validates a scenario with shared overrides. It ignores overrides
// belonging to other files and returns the sorted names declared or used by this file.
func ParseForSuite(data []byte, overrides map[string]string) (*Scenario, []string, error) {
	scenario, err := parseWithVars(data, overrides, true)
	if err != nil {
		return nil, nil, err
	}
	return scenario, slices.Sorted(maps.Keys(scenario.Variables)), nil
}

func parseWithVars(data []byte, overrides map[string]string, allowUnused bool) (*Scenario, error) {
	if len(data) > MaxScenarioBytes {
		return nil, fmt.Errorf("размер сценария превышает 1 МиБ")
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	var document, trailing yaml.Node
	if err := decoder.Decode(&document); err != nil {
		return nil, fmt.Errorf("сценарий YAML: %w", err)
	}
	switch err := decoder.Decode(&trailing); err {
	case io.EOF:
	case nil:
		return nil, fmt.Errorf("сценарий должен содержать один документ YAML")
	default:
		return nil, fmt.Errorf("сценарий YAML: %w", err)
	}

	if len(document.Content) != 1 {
		return nil, fmt.Errorf("сценарий должен содержать один документ YAML")
	}
	node := document.Content[0]
	shape, shapeErr := parseJSON(node, "сценарий", nil)
	if shapeErr == nil {
		shapeErr = schema.Validate(shape)
	}
	scenario, err := parseScenario(node, overrides, allowUnused)
	// Prefer the existing field and line diagnostics when both validators reject a document.
	if err != nil {
		return nil, err
	}
	if shapeErr != nil {
		return nil, fmt.Errorf("структура сценария: %w", shapeErr)
	}
	return scenario, nil
}

func parseScenario(node *yaml.Node, overrides map[string]string, allowUnused bool) (*Scenario, error) {
	root, err := readMapping(node, "сценарий")
	if err != nil {
		return nil, err
	}
	if err := root.only("schema_version", "name", "description", "chat_id", "timeout_seconds", "variables", "fixtures", "steps"); err != nil {
		return nil, err
	}
	version, err := root.integer("schema_version", 0)
	if err != nil {
		return nil, err
	}
	if version != 2 {
		return nil, root.fieldError("schema_version", "ожидается версия 2")
	}
	name, err := root.text("name", true)
	if err != nil {
		return nil, err
	}
	var description string
	if value := root.values["description"]; value != nil {
		if value.Kind != yaml.ScalarNode || value.ShortTag() != "!!str" {
			return nil, root.fieldError("description", "ожидается строка")
		}
		description = value.Value
	}
	chatID, err := root.integer("chat_id", defaultChatID)
	if err != nil {
		return nil, err
	}
	if chatID == 0 {
		return nil, root.fieldError("chat_id", "ожидается ненулевой идентификатор чата")
	}
	timeout, err := root.integer("timeout_seconds", defaultTimeoutSeconds)
	if err != nil {
		return nil, err
	}
	if timeout <= 0 || timeout > maxTimeoutSeconds || int64(int(timeout)) != timeout {
		return nil, root.fieldError("timeout_seconds", "ожидается положительное число секунд в допустимом диапазоне")
	}
	stepsNode := root.values["steps"]
	if stepsNode == nil || stepsNode.Kind != yaml.SequenceNode || stepsNode.ShortTag() != "!!seq" || len(stepsNode.Content) == 0 {
		return nil, root.fieldError("steps", "ожидается непустой список шагов")
	}
	variables, err := readVariables(root.values["variables"], overrides)
	if err != nil {
		return nil, err
	}
	var fixtures map[string]any
	if node := root.values["fixtures"]; node != nil {
		if node.Kind != yaml.MappingNode {
			return nil, root.fieldError("fixtures", "ожидается объект")
		}
		v, err := parseJSON(node, "fixtures", variables)
		if err != nil {
			return nil, err
		}
		fixtures = v.(map[string]any)
	}
	steps, err := parseSteps(stepsNode, variables)
	if err != nil {
		return nil, err
	}
	if !allowUnused {
		if err := variables.checkOverrides(); err != nil {
			return nil, err
		}
	}
	return &Scenario{
		SchemaVersion: int(version), Name: name, Description: description, ChatID: chatID, TimeoutSeconds: int(timeout),
		Fixtures: fixtures, Variables: variables.values, Steps: steps,
	}, nil
}

func parseSteps(node *yaml.Node, variables *scenarioVariables) ([]Step, error) {
	steps := make([]Step, 0, len(node.Content))
	stepIDs := make(map[string]bool)
	savedCalls := make(map[string]bool)
	hasLastWait, inlineQuery, inlineAnswer := false, false, false
	for index, child := range node.Content {
		fields, err := readMapping(child, fmt.Sprintf("steps[%d]", index+1))
		if err != nil {
			return nil, err
		}
		step, err := parseStep(fields, variables)
		if err != nil {
			return nil, err
		}
		if stepIDs[step.ID] {
			return nil, fields.fieldError("id", "повторяющийся идентификатор шага %q", step.ID)
		}
		stepIDs[step.ID] = true
		switch step.Type {
		case "my_chat_member", "send_message", "send_media", "inline_query", "choose_inline_result":
			if step.Type == "choose_inline_result" && !inlineAnswer {
				return nil, fields.fieldError("type", "сначала дождитесь answerInlineQuery для текущего запроса")
			}
			hasLastWait, inlineQuery, inlineAnswer = false, step.Type == "inline_query", false
		case "click_button", "replay_callback":
			inlineQuery, inlineAnswer = false, false
			if step.MessageRef != "" && !savedCalls[step.MessageRef] {
				return nil, fields.fieldError("message_ref", "вызов %q ещё не сохранён", step.MessageRef)
			}
			if step.MessageRef == "" && !hasLastWait {
				return nil, fields.fieldError("selector", "в текущем окне ещё нет wait_call, укажите message_ref")
			}
			hasLastWait = false
		case "wait_call":
			if step.SaveAs != "" {
				if savedCalls[step.SaveAs] {
					return nil, fields.fieldError("save_as", "вызов с именем %q уже сохранён", step.SaveAs)
				}
				savedCalls[step.SaveAs] = true
			}
			hasLastWait = true
			if inlineQuery && strings.EqualFold(step.Method, "answerInlineQuery") {
				inlineAnswer = true
			}
		case "assert":
			ref := step.Assertion.CallRef
			if ref != "" && !savedCalls[ref] {
				return nil, fields.fieldError("assertion", "call_ref ссылается на ещё не сохранённый вызов %q", ref)
			}
			if ref == "" && !hasLastWait {
				return nil, fields.fieldError("assertion", "в текущем окне ещё нет wait_call, укажите call_ref")
			}
		}
		steps = append(steps, step)
	}
	return steps, nil
}

var stepFields = map[string][]string{
	"send_message":         {"text", "entities"},
	"replay_callback":      {"message_ref", "callback_data"},
	"my_chat_member":       {"status"},
	"fixture_event":        {"event", "params"},
	"inline_query":         {"query", "chat_type", "offset"},
	"choose_inline_result": {"result_id", "title"},
	"send_media":           {"media_type", "data", "file_name", "mime_type", "caption", "duration", "width", "height"},
	"click_button":         {"selector", "message_ref"},
	"wait_call":            {"method", "params", "save_as"},
	"assert":               {"assertion"},
}

// ValidStepType keeps validation of saved plans in sync with the scenario parser.
func ValidStepType(name string) bool {
	_, ok := stepFields[name]
	return ok
}

func parseStep(fields yamlFields, variables *scenarioVariables) (Step, error) {
	var step Step
	var err error
	step.ID, err = fields.text("id", true)
	if err != nil {
		return step, err
	}
	fields.path += fmt.Sprintf(" (%s)", step.ID)
	step.Type, err = fields.text("type", true)
	if err != nil {
		return step, err
	}
	allowed, ok := stepFields[step.Type]
	if !ok {
		return step, fields.fieldError("type", "неизвестный тип шага %q", step.Type)
	}
	if err := fields.only(append([]string{"id", "type", "description"}, allowed...)...); err != nil {
		return step, err
	}
	if description := fields.values["description"]; description != nil {
		if description.Kind != yaml.ScalarNode || description.ShortTag() != "!!str" {
			return step, fields.fieldError("description", "ожидается строка")
		}
		step.Description, err = variables.resolve(description, fields.path+".description", false)
		if err != nil {
			return step, err
		}
	}

	switch step.Type {
	case "fixture_event":
		step.Event, err = variables.nonBlankText(fields, "event", true)
		if err == nil && fields.values["params"] != nil {
			step.Params, err = parseStringMap(fields.values["params"], fields.path+".params", variables)
		}
	case "send_media", "inline_query", "choose_inline_result":
		err = parseEvent(&step, fields, variables)
	case "send_message":
		step.Text, err = variables.nonBlankText(fields, "text", true)
		if err == nil && fields.values["entities"] != nil {
			err = parseEntities(&step, fields, variables)
		}
	case "my_chat_member":
		step.MemberStatus, err = fields.text("status", true)
		if err == nil && step.MemberStatus != "kicked" && step.MemberStatus != "member" {
			return step, fields.fieldError("status", "ожидается kicked или member")
		}
	case "replay_callback":
		step.MessageRef, err = fields.text("message_ref", true)
		if err == nil {
			step.CallbackData, err = variables.nonBlankText(fields, "callback_data", true)
		}
		if len(step.CallbackData) > 64 {
			return step, fields.fieldError("callback_data", "допустимо до 64 байт")
		}
	case "click_button":
		step.MessageRef, err = fields.text("message_ref", false)
		if err == nil {
			step.Selector, err = parseSelector(fields.values["selector"], fields.path+".selector", variables)
		}
	case "wait_call":
		step.Method, err = variables.nonBlankText(fields, "method", true)
		if err == nil {
			step.SaveAs, err = fields.text("save_as", false)
		}
		if err == nil && fields.values["params"] != nil {
			step.Params, err = parseStringMap(fields.values["params"], fields.path+".params", variables)
		}
	case "assert":
		step.Assertion, err = parseAssertion(fields.values["assertion"], fields.path+".assertion", variables)
	}
	return step, err
}

func parseSelector(node *yaml.Node, path string, variables *scenarioVariables) (Selector, error) {
	var selector Selector
	fields, err := readMapping(node, path)
	if err != nil {
		return selector, err
	}
	if err := fields.only("text", "text_contains", "callback_data", "callback_data_contains"); err != nil {
		return selector, err
	}
	if len(fields.values) != 1 {
		return selector, nodeError(node, path, "укажите ровно одно поле селектора кнопки")
	}
	for key, dst := range map[string]*string{
		"text": &selector.Text, "text_contains": &selector.TextContains,
		"callback_data": &selector.CallbackData, "callback_data_contains": &selector.CallbackDataContains,
	} {
		if fields.values[key] != nil {
			*dst, err = variables.nonBlankText(fields, key, true)
			return selector, err
		}
	}
	return selector, nil
}

func parseAssertion(node *yaml.Node, path string, variables *scenarioVariables) (Assertion, error) {
	var assertion Assertion
	fields, err := readMapping(node, path)
	if err != nil {
		return assertion, err
	}
	if err := fields.only("kind", "expected", "call_ref", "soft"); err != nil {
		return assertion, err
	}
	assertion.Kind, err = fields.text("kind", true)
	if err != nil {
		return assertion, err
	}
	assertion.CallRef, err = fields.text("call_ref", false)
	if err != nil {
		return assertion, err
	}
	if soft := fields.values["soft"]; soft != nil {
		if soft.Kind != yaml.ScalarNode || soft.ShortTag() != "!!bool" || soft.Decode(&assertion.Soft) != nil {
			return assertion, fields.fieldError("soft", "ожидается логическое значение true или false")
		}
	}
	expected := fields.values["expected"]
	if expected == nil {
		return assertion, fields.fieldError("expected", "обязательное поле")
	}
	switch assertion.Kind {
	case "text_equals", "text_contains", "text_not_contains", "text_regex", "button_text", "button_absent":
		if expected.Kind != yaml.ScalarNode || expected.ShortTag() != "!!str" {
			return assertion, fields.fieldError("expected", "ожидается строка")
		}
		isRegex := assertion.Kind == "text_regex"
		value, err := variables.resolve(expected, path+".expected", isRegex)
		if err != nil {
			return assertion, err
		}
		if isRegex {
			if _, err := regexp.Compile(value); err != nil {
				return assertion, fields.fieldError("expected", "некорректное регулярное выражение: %v", err)
			}
		}
		assertion.Expected = value
	case "params_contains", "params_match", "params_equals", "button_urls":
		assertion.Expected, err = parseStringMap(expected, path+".expected", variables)
		if err == nil && assertion.Kind == "button_urls" {
			links := assertion.Expected.(map[string]string)
			if len(links) == 0 {
				return assertion, fields.fieldError("expected", "укажите подпись кнопки и её URL")
			}
			for label, url := range links {
				if strings.TrimSpace(label) == "" || strings.TrimSpace(url) == "" {
					return assertion, fields.fieldError("expected", "подпись кнопки и её URL должны быть непустыми")
				}
			}
		}
	case "response_contains", "response_equals":
		assertion.Expected, err = parseJSON(expected, path+".expected", variables)
	default:
		return assertion, fields.fieldError("kind", "неизвестный вид проверки %q", assertion.Kind)
	}
	return assertion, err
}

func parseStringMap(node *yaml.Node, path string, variables *scenarioVariables) (map[string]string, error) {
	fields, err := readMapping(node, path)
	if err != nil {
		return nil, err
	}
	values := make(map[string]string, len(fields.values))
	for i := 0; i < len(node.Content); i += 2 {
		k, v := node.Content[i], node.Content[i+1]
		if v.Kind != yaml.ScalarNode || v.ShortTag() != "!!str" {
			return nil, fields.fieldError(k.Value, "ожидается строка, заключите число или логическое значение в кавычки")
		}
		values[k.Value] = v.Value
		if variables != nil {
			values[k.Value], err = variables.resolve(v, path+"."+k.Value, false)
			if err != nil {
				return nil, err
			}
		}
	}
	return values, nil
}

type yamlFields struct {
	node   *yaml.Node
	path   string
	values map[string]*yaml.Node
}

func readMapping(node *yaml.Node, path string) (yamlFields, error) {
	fields := yamlFields{node: node, path: path}
	if node == nil || node.Kind != yaml.MappingNode || node.ShortTag() != "!!map" {
		return fields, nodeError(node, path, "ожидается объект YAML")
	}
	fields.values = make(map[string]*yaml.Node, len(node.Content)/2)
	for i := 0; i < len(node.Content); i += 2 {
		key := node.Content[i]
		if key.Kind != yaml.ScalarNode || key.ShortTag() != "!!str" {
			return fields, nodeError(key, path, "ключ объекта должен быть строкой")
		}
		if fields.values[key.Value] != nil {
			return fields, nodeError(key, path, "повторяющийся ключ %q", key.Value)
		}
		fields.values[key.Value] = node.Content[i+1]
	}
	return fields, nil
}

func (f yamlFields) only(allowed ...string) error {
	for i := 0; i < len(f.node.Content); i += 2 {
		key := f.node.Content[i]
		if !slices.Contains(allowed, key.Value) {
			return nodeError(key, f.path, "недопустимое поле %q", key.Value)
		}
	}
	return nil
}

func (f yamlFields) text(key string, required bool) (string, error) {
	node := f.values[key]
	if node == nil && !required {
		return "", nil
	}
	if node == nil || node.Kind != yaml.ScalarNode || node.ShortTag() != "!!str" || strings.TrimSpace(node.Value) == "" {
		return "", f.fieldError(key, "ожидается непустая строка")
	}
	return node.Value, nil
}

func (f yamlFields) integer(key string, fallback int64) (int64, error) {
	node := f.values[key]
	if node == nil {
		return fallback, nil
	}
	if node.Kind == yaml.ScalarNode && node.ShortTag() == "!!int" {
		if number, err := strconv.ParseInt(strings.ReplaceAll(node.Value, "_", ""), 0, 64); err == nil {
			return number, nil
		}
	}
	return 0, f.fieldError(key, "ожидается целое число в диапазоне int64")
}

func (f yamlFields) fieldError(key, format string, args ...any) error {
	node := f.values[key]
	if node == nil {
		node = f.node
	}
	return nodeError(node, f.path+"."+key, format, args...)
}

func nodeError(node *yaml.Node, path, format string, args ...any) error {
	detail := fmt.Sprintf(format, args...)
	if node == nil {
		return fmt.Errorf("%s: %s", path, detail)
	}
	return fmt.Errorf("строка %d, %s: %s", node.Line, path, detail)
}

func yamlInteger(value string) (*big.Int, bool) {
	return new(big.Int).SetString(strings.ReplaceAll(value, "_", ""), 0)
}

var yamlDecimal = regexp.MustCompile(`^([+-]?)([0-9]*)(\.[0-9]*)?([eE][+-]?[0-9]+)?$`)

func jsonNumber(node *yaml.Node) (json.Number, bool) {
	if node.ShortTag() == "!!int" {
		number, ok := yamlInteger(node.Value)
		if !ok {
			return "", false
		}
		return json.Number(number.String()), true
	}
	// Keep the decimal digits and exponent instead of rounding through float64.
	parts := yamlDecimal.FindStringSubmatch(strings.ReplaceAll(node.Value, "_", ""))
	if parts == nil || (parts[2] == "" && len(parts[3]) <= 1) {
		return "", false
	}
	sign, whole, fraction, exponent := parts[1], parts[2], parts[3], parts[4]
	if sign == "+" {
		sign = ""
	}
	whole = strings.TrimLeft(whole, "0")
	if whole == "" {
		whole = "0"
	}
	if fraction == "." {
		fraction = ""
	}
	return json.Number(sign + whole + fraction + exponent), true
}

// A nil resolver preserves the original YAML scalar types for structural validation.
// Response expectations restore plain numeric values that yaml.v3 tagged as strings.
func parseJSON(node *yaml.Node, path string, variables *scenarioVariables) (any, error) {
	switch node.Kind {
	case yaml.MappingNode:
		fields, err := readMapping(node, path)
		if err != nil {
			return nil, err
		}
		object := make(map[string]any, len(fields.values))
		for i := 0; i < len(node.Content); i += 2 {
			key, value := node.Content[i].Value, node.Content[i+1]
			object[key], err = parseJSON(value, path+"."+key, variables)
			if err != nil {
				return nil, err
			}
		}
		return object, nil
	case yaml.SequenceNode:
		if node.ShortTag() == "!!seq" {
			values := make([]any, len(node.Content))
			for i, child := range node.Content {
				value, err := parseJSON(child, fmt.Sprintf("%s[%d]", path, i+1), variables)
				if err != nil {
					return nil, err
				}
				values[i] = value
			}
			return values, nil
		}
	case yaml.ScalarNode:
		switch node.ShortTag() {
		case "!!null":
			switch node.Value {
			case "", "~", "null", "Null", "NULL":
				return nil, nil
			}
		case "!!str":
			if variables == nil {
				return node.Value, nil
			}
			// yaml.v3 resolves plain numbers that overflow float64 as strings.
			if node.Style == 0 && node.Value != "" && strings.ContainsRune("+-.0123456789", rune(node.Value[0])) {
				if number, ok := jsonNumber(node); ok {
					return number, nil
				}
				if strings.HasPrefix(strings.TrimLeft(node.Value, "+-"), "0") {
					if number, ok := yamlInteger(node.Value); ok {
						return json.Number(number.String()), nil
					}
				}
			}
			return variables.resolve(node, path, false)
		case "!!bool":
			var value bool
			if node.Decode(&value) == nil {
				return value, nil
			}
		case "!!int", "!!float":
			if number, ok := jsonNumber(node); ok {
				return number, nil
			}
		}
	}
	return nil, nodeError(node, path, "ожидается значение JSON, недопустимый тип YAML %s", node.ShortTag())
}
