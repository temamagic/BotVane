// Package reporting stores, renders, and compares local runner artifacts.
package reporting

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"botvane/internal/runner"
)

// Save writes a private artifact and publishes it atomically under a unique name.
func Save(dir string, report runner.Report) (string, error) {
	if err := validate(report); err != nil {
		return "", err
	}
	if report.Steps == nil {
		report.Steps = []runner.StepResult{}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("создание каталога отчётов: %w", err)
	}
	file, err := os.CreateTemp(dir, ".run-*")
	if err != nil {
		return "", fmt.Errorf("создание файла отчёта: %w", err)
	}
	defer os.Remove(file.Name())

	encoder := json.NewEncoder(file)
	encoder.SetIndent("", "  ")
	encoder.SetEscapeHTML(false)
	err = encoder.Encode(report)
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err := errors.Join(err, closeErr); err != nil {
		return "", fmt.Errorf("запись отчёта: %w", err)
	}

	suffix, _ := strings.CutPrefix(filepath.Base(file.Name()), ".run-")
	stamp := time.Now().UTC().Format("20060102T150405.000000000Z")
	path := filepath.Join(dir, stamp+"-"+fileLabel(report.Name)+"-"+suffix+".json")
	// The link publishes a complete file and fails if the destination exists.
	if err := os.Link(file.Name(), path); err != nil {
		return "", fmt.Errorf("публикация отчёта: %w", err)
	}
	return path, nil
}

func fileLabel(name string) string {
	var label strings.Builder
	for _, r := range name {
		if label.Len() >= 80 {
			break
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' {
			label.WriteRune(r)
		} else {
			label.WriteByte('-')
		}
	}
	if name := strings.Trim(label.String(), "-_"); name != "" {
		return name
	}
	return "scenario"
}

// Load reads one BotVane artifact, including reports created before versioning.
func Load(path string) (runner.Report, error) {
	file, err := os.Open(path)
	if err != nil {
		return runner.Report{}, err
	}
	defer file.Close()
	report, err := Decode(file)
	if err != nil {
		return runner.Report{}, fmt.Errorf("отчёт %q: %w", path, err)
	}
	return report, nil
}

// Decode reads and validates a report from an already opened artifact.
func Decode(source io.Reader) (runner.Report, error) {
	raw, err := readReportJSON(source)
	if err != nil {
		return runner.Report{}, err
	}
	if err := checkMetadata(json.NewDecoder(bytes.NewReader(raw)), reportFields, "отчёт"); err != nil {
		return runner.Report{}, err
	}
	// Retain the difference between absent evidence and an observed JSON null.
	var input struct {
		runner.Report
		Steps []struct {
			runner.StepResult
			Expected json.RawMessage `json:"expected"`
			Actual   json.RawMessage `json:"actual"`
		} `json:"steps"`
	}
	if err := json.Unmarshal(raw, &input); err != nil {
		return runner.Report{}, err
	}
	if input.Steps == nil {
		return runner.Report{}, errors.New("ожидается массив steps")
	}
	report := input.Report
	report.Steps = make([]runner.StepResult, 0, len(input.Steps))
	for _, entry := range input.Steps {
		step := entry.StepResult
		step.Expected = decodeEvidence(entry.Expected)
		step.Actual = decodeEvidence(entry.Actual)
		report.Steps = append(report.Steps, step)
	}
	return report, validate(report)
}

func readReportJSON(source io.Reader) (json.RawMessage, error) {
	decoder := json.NewDecoder(source)
	var raw json.RawMessage
	if err := decoder.Decode(&raw); err != nil {
		return nil, err
	}
	if err := decoder.Decode(new(discardJSON)); err != io.EOF {
		return nil, errors.New("после отчёта найдены лишние данные")
	}
	return raw, nil
}

func decodeEvidence(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	if string(raw) == "null" {
		return raw
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	// The outer decoder has already validated this JSON value.
	_ = decoder.Decode(&value)
	return value
}

func validate(report runner.Report) error {
	if report.Version != 0 && report.Version != runner.ReportVersion {
		return fmt.Errorf("неподдерживаемая версия отчёта %d", report.Version)
	}
	if !validStatus(report.Status) ||
		(strings.TrimSpace(report.Name) == "" && report.Status != "error") ||
		(report.Status == "error" && report.Error == "") {
		return errors.New("нет имени сценария или корректного статуса запуска")
	}

	planned := make(map[string]bool, len(report.Plan))
	for _, step := range report.Plan {
		if strings.TrimSpace(step.ID) == "" || !runner.ValidStepType(step.Type) || planned[step.ID] {
			return fmt.Errorf("некорректный шаг %q в плане", step.ID)
		}
		planned[step.ID] = true
	}

	seen := make(map[string]bool, len(report.Steps))
	status := "passed"
	for index, step := range report.Steps {
		if strings.TrimSpace(step.ID) == "" || !runner.ValidStepType(step.Type) || !validStatus(step.Status) || seen[step.ID] {
			return fmt.Errorf("некорректный результат шага %q", step.ID)
		}
		if len(report.Plan) > 0 {
			// A run executes an ordered prefix of the plan. Comparisons can
			// still match two different plans by ID.
			if index >= len(report.Plan) || report.Plan[index].ID != step.ID || report.Plan[index].Type != step.Type {
				return fmt.Errorf("результат шага %q не соответствует позиции %d в плане", step.ID, index+1)
			}
		}
		seen[step.ID] = true
		if step.Status == "error" || (step.Status == "failed" && status == "passed") {
			status = step.Status
		}
	}
	if report.Status != status && report.Status != "error" {
		return errors.New("статус запуска не соответствует результатам шагов")
	}
	if report.Status == "passed" && (len(seen) == 0 || len(planned) > len(seen)) {
		return errors.New("успешный отчёт должен содержать результаты всех шагов")
	}
	return nil
}

func validStatus(value string) bool {
	return value == "passed" || value == "failed" || value == "error"
}
