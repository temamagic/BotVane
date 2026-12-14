package reporting

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"botvane/internal/runner"
)

type Comparison struct {
	Name           string           `json:"name"`
	BaselineStatus string           `json:"baseline_status"`
	CurrentStatus  string           `json:"current_status"`
	BaselineError  string           `json:"baseline_error,omitempty"`
	CurrentError   string           `json:"current_error,omitempty"`
	Regression     bool             `json:"regression"`
	Steps          []StepComparison `json:"steps"`
}

type StepComparison struct {
	ID         string             `json:"id"`
	Status     string             `json:"status"`
	Regression bool               `json:"regression"`
	Changed    bool               `json:"changed,omitempty"`
	Baseline   *runner.StepResult `json:"baseline,omitempty"`
	Current    *runner.StepResult `json:"current,omitempty"`
}

// Compare matches steps by ID within the same named scenario.
func Compare(base, current runner.Report) (Comparison, error) {
	if err := validate(base); err != nil {
		return Comparison{}, fmt.Errorf("базовый отчёт: %w", err)
	}
	if err := validate(current); err != nil {
		return Comparison{}, fmt.Errorf("текущий отчёт: %w", err)
	}
	if strings.TrimSpace(base.Name) == "" || strings.TrimSpace(current.Name) == "" {
		return Comparison{}, errors.New("в обоих отчётах требуется имя сценария")
	}
	if base.Name != current.Name {
		return Comparison{}, fmt.Errorf("отчёты разных сценариев (%q и %q)", base.Name, current.Name)
	}

	comparison := Comparison{
		Name: base.Name, BaselineStatus: base.Status, CurrentStatus: current.Status,
		BaselineError: base.Error, CurrentError: current.Error,
		// Infrastructure failures leave the candidate unverified.
		Regression: current.Status == "error" || base.Status == "passed" && current.Status != "passed",
		Steps:      []StepComparison{},
	}
	baselineSteps, currentSteps := reportSteps(base), reportSteps(current)
	before := make(map[string]*runner.StepResult, len(baselineSteps))
	after := make(map[string]*runner.StepResult, len(currentSteps))
	for index := range baselineSteps {
		step := &baselineSteps[index]
		before[step.ID] = step
	}
	for index := range currentSteps {
		step := &currentSteps[index]
		after[step.ID] = step
	}
	for _, step := range baselineSteps {
		change := compareStep(step.ID, before[step.ID], after[step.ID])
		comparison.Steps = append(comparison.Steps, change)
		comparison.Regression = comparison.Regression || change.Regression
	}
	for _, step := range currentSteps {
		if before[step.ID] == nil {
			change := compareStep(step.ID, nil, after[step.ID])
			comparison.Steps = append(comparison.Steps, change)
			comparison.Regression = comparison.Regression || change.Regression
		}
	}
	return comparison, nil
}

func compareStep(id string, before, after *runner.StepResult) StepComparison {
	change := StepComparison{ID: id, Baseline: before, Current: after}
	switch {
	case before == nil:
		change.Status = "new"
		change.Regression = stepFailed(after.Status)
	case after == nil:
		change.Status = "missing"
		change.Regression = before.Status == "passed"
	default:
		change.Changed = stepChanged(*before, *after)
		switch {
		case after.Status == "not_run":
			change.Status = "not_run"
			change.Regression = before.Status == "passed"
		case stepFailed(after.Status):
			change.Status = "failed"
			change.Regression = before.Status != "failed" || after.Status == "error"
		case stepFailed(before.Status):
			change.Status = "fixed"
		case change.Changed:
			change.Status = "changed"
		default:
			change.Status = "unchanged"
		}
	}
	return change
}

func stepFailed(status string) bool {
	return status == "failed" || status == "error"
}

func stepChanged(before, after runner.StepResult) bool {
	if before.Status != after.Status || before.Type != after.Type || before.Error != after.Error ||
		before.ObservationMissing != after.ObservationMissing ||
		before.Action != "" && after.Action != "" &&
			(before.Action != after.Action || before.Description != after.Description) ||
		!equalEvidence(before.Expected, after.Expected) || !equalEvidence(before.Actual, after.Actual) {
		return true
	}
	if before.Type != "wait_call" {
		return false
	}
	if before.Call == nil || after.Call == nil {
		return before.Call != after.Call
	}
	return before.Call.Method != after.Call.Method || before.Call.Status != after.Call.Status ||
		before.Call.ResponseUnsent() != after.Call.ResponseUnsent() ||
		!reflect.DeepEqual(before.Call.Params, after.Call.Params) || !equalEvidence(before.Call.Response, after.Call.Response)
}

func equalEvidence(before, after any) bool {
	if before == nil || after == nil {
		return before == nil && after == nil
	}
	left, leftErr := json.Marshal(before)
	right, rightErr := json.Marshal(after)
	return leftErr == nil && rightErr == nil && runner.EqualJSON(left, right)
}

func (comparison Comparison) String() string {
	var output strings.Builder
	fmt.Fprintf(&output, "Сценарий %q — %s → %s\n", comparison.Name, statusLabel(comparison.BaselineStatus), statusLabel(comparison.CurrentStatus))
	if comparison.BaselineError != "" {
		fmt.Fprintf(&output, "Базовый запуск — %s\n", comparison.BaselineError)
	}
	if comparison.CurrentError != "" {
		fmt.Fprintf(&output, "Текущий запуск — %s\n", comparison.CurrentError)
	}
	for _, step := range comparison.Steps {
		fmt.Fprintln(&output, step.Heading())
		if step.Changed || step.Status == "missing" {
			writeComparedStep(&output, "Базовый шаг", step.Baseline)
		}
		if step.Status != "unchanged" {
			writeComparedStep(&output, "Текущий шаг", step.Current)
		}
	}
	if comparison.Regression {
		output.WriteString("Обнаружена регрессия или ошибка выполнения.\n")
	} else {
		output.WriteString("Новых регрессий нет.\n")
	}
	return output.String()
}

// Heading identifies the step and the transition between its two statuses.
func (step StepComparison) Heading() string {
	before, after := "", ""
	if step.Baseline != nil {
		before = step.Baseline.Status
	}
	if step.Current != nil {
		after = step.Current.Status
	}
	label := fmt.Sprintf("[%s] %s (%s → %s)", step.ID, changeLabel(step.Status), statusLabel(before), statusLabel(after))
	if step.Regression {
		label += " — регрессия"
	}
	return label
}

// Evidence renders both sides without a JavaScript number conversion.
func (step StepComparison) Evidence() string {
	var output strings.Builder
	writeComparedStep(&output, "Базовый шаг", step.Baseline)
	writeComparedStep(&output, "Текущий шаг", step.Current)
	return output.String()
}

func writeComparedStep(output *strings.Builder, label string, step *runner.StepResult) {
	if step == nil {
		return
	}
	fmt.Fprintf(output, "   %s — %s\n", label, stepAction(*step))
	writeDescription(output, step.Description, "   ")
	if step.Status != "not_run" {
		writeObservation(output, *step, "   ", step.Type == "wait_call")
	}
}

func changeLabel(status string) string {
	switch status {
	case "new":
		return "новый шаг"
	case "missing":
		return "шаг отсутствует"
	case "not_run":
		return "шаг не выполнялся"
	case "fixed":
		return "исправлен"
	case "failed":
		return "шаг завершился неуспешно"
	case "changed":
		return "изменился"
	default:
		return "без изменений"
	}
}
