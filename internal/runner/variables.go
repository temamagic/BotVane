package runner

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

const variableName = `[A-Za-z_][A-Za-z0-9_]*`

// MaxScenarioExpandedBytes bounds the combined byte length of all substituted fields.
const MaxScenarioExpandedBytes = 8 << 20

var (
	validVariable = regexp.MustCompile(`^` + variableName + `$`)
	placeholder   = regexp.MustCompile(`\{\{[[:space:]]*` + variableName + `[[:space:]]*\}\}`)
)

type scenarioVariables struct {
	values    map[string]string
	unused    map[string]string // Overrides without a declared default or template reference.
	remaining int
}

func readVariables(node *yaml.Node, overrides map[string]string) (*scenarioVariables, error) {
	variables := &scenarioVariables{remaining: MaxScenarioExpandedBytes}
	if node != nil {
		values, err := parseStringMap(node, "variables", nil)
		if err != nil {
			return nil, err
		}
		for i := 0; i < len(node.Content); i += 2 {
			key := node.Content[i]
			if !validVariable.MatchString(key.Value) {
				return nil, nodeError(key, "variables", "недопустимое имя переменной %q", key.Value)
			}
		}
		variables.values = values
	}
	if len(overrides) != 0 {
		variables.unused = make(map[string]string)
		for _, key := range slices.Sorted(maps.Keys(overrides)) {
			if !validVariable.MatchString(key) {
				return nil, fmt.Errorf("variables: недопустимое имя переменной %q", key)
			}
			if _, declared := variables.values[key]; declared {
				variables.values[key] = overrides[key]
			} else {
				variables.unused[key] = overrides[key]
			}
		}
	}
	return variables, nil
}

func (v *scenarioVariables) checkOverrides() error {
	if len(v.unused) == 0 {
		return nil
	}
	keys := slices.Sorted(maps.Keys(v.unused))
	return fmt.Errorf("variables: переменная %q не объявлена и не используется в шаблоне", keys[0])
}

func (v *scenarioVariables) lookup(key string) (string, bool) {
	if value, ok := v.values[key]; ok {
		return value, true
	}
	value, ok := v.unused[key]
	if ok {
		if v.values == nil {
			v.values = make(map[string]string)
		}
		v.values[key] = value
		delete(v.unused, key)
	}
	return value, ok
}

func (v *scenarioVariables) resolve(node *yaml.Node, path string, quoteRegex bool) (string, error) {
	text := node.Value
	matches := placeholder.FindAllStringIndex(text, -1)
	if len(matches) == 0 {
		return text, nil
	}
	remaining := v.remaining
	previous := 0
	for _, match := range matches {
		start, end := match[0], match[1]
		remaining -= start - previous
		key := strings.TrimSpace(text[start+2 : end-2])
		value, ok := v.lookup(key)
		if !ok {
			return "", nodeError(node, path, "для переменной %q не задано значение", key)
		}
		remaining -= len(value)
		if remaining < 0 {
			break
		}
		if quoteRegex {
			// QuoteMeta escapes the standard metacharacters. A dash also
			// needs escaping when the template uses a character class.
			for i := 0; i < len(value); i++ {
				if strings.ContainsRune(`\.+*?()|[]{}^$-`, rune(value[i])) {
					remaining--
				}
			}
		}
		previous = end
		if remaining < 0 {
			break
		}
	}
	remaining -= len(text) - previous
	if remaining < 0 {
		return "", nodeError(node, path, "суммарный размер строк после подстановки превышает %d МиБ", MaxScenarioExpandedBytes>>20)
	}

	var resolved strings.Builder
	resolved.Grow(v.remaining - remaining)
	v.remaining = remaining
	previous = 0
	for _, match := range matches {
		start, end := match[0], match[1]
		resolved.WriteString(text[previous:start])
		key := strings.TrimSpace(text[start+2 : end-2])
		value := v.values[key]
		if quoteRegex {
			value = strings.ReplaceAll(regexp.QuoteMeta(value), "-", "\\-")
		}
		resolved.WriteString(value)
		previous = end
	}
	resolved.WriteString(text[previous:])
	return resolved.String(), nil
}

func (v *scenarioVariables) nonBlankText(fields yamlFields, key string, required bool) (string, error) {
	value, err := fields.text(key, required)
	if err != nil || value == "" {
		return value, err
	}
	value, err = v.resolve(fields.values[key], fields.path+"."+key, false)
	if err == nil && strings.TrimSpace(value) == "" {
		err = fields.fieldError(key, "после подстановки ожидается непустая строка")
	}
	return value, err
}
