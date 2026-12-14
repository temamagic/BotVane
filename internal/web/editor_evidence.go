package web

import (
	"encoding/json"

	"botvane/internal/runner"
)

type stepEvidence struct {
	Expected string `json:"expected,omitempty"`
	Actual   string `json:"actual,omitempty"`
	Raw      string `json:"raw"`
}

func runStepEvidence(steps []runner.StepResult) []stepEvidence {
	evidence := make([]stepEvidence, len(steps))
	for i, step := range steps {
		evidence[i] = stepEvidence{
			Expected: formatEvidence(step.Expected),
			Raw:      formatEvidence(step),
		}
		if !step.ObservationMissing {
			evidence[i].Actual = formatEvidence(step.Actual)
		}
	}
	return evidence
}

func formatEvidence(value any) string {
	if value == nil {
		return ""
	}
	if text, ok := value.(string); ok && text != "" {
		return text
	}
	// Evidence contains report fields already required to be JSON-serializable.
	content, _ := json.MarshalIndent(value, "", "  ")
	return string(content)
}
