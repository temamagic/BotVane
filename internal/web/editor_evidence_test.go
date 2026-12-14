package web

import (
	"encoding/json"
	"strings"
	"testing"

	"botvane/internal/runner"
)

func TestRunStepEvidencePreservesNumbersAndNull(t *testing.T) {
	const number = "9007199254740993"
	evidence := runStepEvidence([]runner.StepResult{
		{Expected: json.Number(number), Actual: json.RawMessage("null")},
		{Actual: json.RawMessage("null"), ObservationMissing: true},
		{Expected: "", Actual: "текст"},
		{},
	})
	if evidence[0].Expected != number || evidence[0].Actual != "null" ||
		!strings.Contains(evidence[0].Raw, `"expected": `+number) ||
		!strings.Contains(evidence[0].Raw, `"actual": null`) {
		t.Fatalf("unexpected numeric or null evidence: %+v", evidence[0])
	}
	if evidence[1].Actual != "" || !strings.Contains(evidence[1].Raw, `"observation_missing": true`) {
		t.Fatalf("missing observation flag was lost: %+v", evidence[1])
	}
	if evidence[2].Expected != `""` || evidence[2].Actual != "текст" {
		t.Fatalf("text evidence was changed: %+v", evidence[2])
	}
	if evidence[3].Expected != "" || evidence[3].Actual != "" {
		t.Fatalf("fields were added for absent evidence: %+v", evidence[3])
	}
}
