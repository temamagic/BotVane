package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInvalidScenarioHasMachineReadableDiagnostic(t *testing.T) {
	file := filepath.Join(t.TempDir(), "broken.yaml")
	if err := os.WriteFile(file, []byte("steps: ["), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, diagnostics bytes.Buffer
	code := execute(context.Background(), []string{"run", "-format", "json", file}, &out, &diagnostics)
	var result struct{ Status, Error string }
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if code != 2 || result.Status != "error" || !strings.Contains(result.Error, "broken.yaml") {
		t.Fatalf("exit %d, report %+v, stderr %q", code, result, diagnostics.String())
	}
}

func TestValidateWorksOffline(t *testing.T) {
	t.Setenv("TGFAKE_URL", "http://127.0.0.1:0")
	var out, diagnostics bytes.Buffer
	code := execute(context.Background(), []string{"validate", "../../scenarios/menu.yaml"}, &out, &diagnostics)
	if code != 0 || !strings.Contains(out.String(), "Demo menu") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out.String(), diagnostics.String())
	}
}

func TestSuiteResolvesSharedOverridesAndRejectsTyposBeforeRunning(t *testing.T) {
	files, err := suiteFiles([]string{"../../scenarios/menu.yaml", "../../scenarios/parameter-echo.yaml", "../../scenarios/menu.yaml"})
	if err != nil || len(files) != 2 {
		t.Fatalf("files %q, err %v", files, err)
	}
	cases, err := prepareSuite(files, map[string]string{"order": "A=B #24"})
	if err != nil || len(cases) != 2 {
		t.Fatalf("cases: %v, error: %v", cases, err)
	}
	if cases[0].scenario.Steps[0].Text != "/start" || cases[1].scenario.Steps[0].Text != "/echo A=B #24" {
		t.Fatalf("unexpected prepared inputs: %v", cases)
	}
	var out, diagnostics bytes.Buffer
	code := execute(t.Context(), []string{"suite", "-var", "oder=typo", "-format", "json", "../../scenarios"}, &out, &diagnostics)
	var result suiteOutput
	if err := json.Unmarshal(out.Bytes(), &result); code != 2 || err != nil ||
		result.Status != "error" || result.Scenarios == nil || len(result.Scenarios) != 0 ||
		!strings.Contains(result.Error, "oder") || strings.Contains(result.Error, "tgfake") {
		t.Fatalf("exit %d, output %s, error %s", code, &out, &diagnostics)
	}
}

func TestSuitePreservesRunErrorWhenArtifactWriteFails(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(dir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var out, diagnostics bytes.Buffer
	code := execute(t.Context(), []string{
		"suite", "-format", "json", "-url", "invalid-url", "-reports-dir", dir, "../../scenarios/menu.yaml",
	}, &out, &diagnostics)
	var result suiteOutput
	if err := json.Unmarshal(out.Bytes(), &result); code != 2 || err != nil ||
		result.Status != "error" || len(result.Scenarios) != 1 {
		t.Fatalf("exit %d, decode %v, stdout %s, stderr %s", code, err, &out, &diagnostics)
	}
	entry := result.Scenarios[0]
	if entry.Status != "error" || !strings.Contains(entry.Error, "tgfake URL") ||
		!strings.Contains(entry.ArtifactError, "not-a-directory") || entry.Artifact != "" {
		t.Fatalf("expected run and save errors, got %+v", entry)
	}
}

func TestCompareHistoryExitCodes(t *testing.T) {
	dir := t.TempDir()
	baseline := filepath.Join(dir, "baseline.json")
	if err := os.WriteFile(baseline, []byte(`{"name":"demo","status":"passed","steps":[{"id":"a","type":"assert","status":"passed"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name string
		json string
		code int
	}{
		{"unchanged", `{"name":"demo","status":"passed","steps":[{"id":"a","type":"assert","status":"passed"}]}`, 0},
		{"unverified candidate", `{"name":"demo","status":"error","error":"stand unavailable","steps":[]}`, 1},
		{"invalid candidate", `{"name":"demo","status":"passed","steps":[]}`, 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			current := filepath.Join(dir, "current.json")
			if err := os.WriteFile(current, []byte(test.json), 0o600); err != nil {
				t.Fatal(err)
			}
			var out, diagnostics bytes.Buffer
			code := execute(t.Context(), []string{"compare", "-format", "json", baseline, current}, &out, &diagnostics)
			if code != test.code || !json.Valid(out.Bytes()) {
				t.Fatalf("exit %d, want %d, stdout %q, stderr %q", code, test.code, &out, &diagnostics)
			}
		})
	}
}

func TestDescribeReturnsResolvedPlanAndAuthorContext(t *testing.T) {
	var out, diagnostics bytes.Buffer
	code := execute(t.Context(), []string{"describe", "-format", "json", "-var", "order=one", "-var", "order=two", "../../scenarios/parameter-echo.yaml"}, &out, &diagnostics)
	var result struct {
		Steps []struct{ Action, Description string }
	}
	if err := json.Unmarshal(out.Bytes(), &result); code != 0 || err != nil || len(result.Steps) != 4 {
		t.Fatalf("exit %d, decode %v, stdout %s, stderr %s", code, err, &out, &diagnostics)
	}
	if !strings.Contains(result.Steps[0].Action, "/echo two") || result.Steps[3].Description == "" {
		t.Fatalf("plan %+v", result.Steps)
	}
}
