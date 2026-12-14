package reporting

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"botvane/internal/runner"
)

func TestLoadLegacyReport(t *testing.T) {
	report, err := Load("testdata/legacy-menu.json")
	if err != nil {
		t.Fatal(err)
	}
	if report.Version != 0 || report.Status != "passed" || len(report.Steps) == 0 {
		t.Fatalf("unexpected legacy report: %+v", report)
	}
	for _, fragment := range []string{"Demo menu", "[menu]", "Choose an option", "успешно"} {
		if !strings.Contains(Render(report), fragment) {
			t.Errorf("rendered legacy report is missing %q", fragment)
		}
	}
}

func TestSaveConcurrentArtifacts(t *testing.T) {
	const count = 12
	dir := filepath.Join(t.TempDir(), "runs")
	report := runner.Report{
		Version: runner.ReportVersion, Name: "Проверка/меню", Status: "passed",
		Steps: []runner.StepResult{{ID: "check", Type: "assert", Status: "passed", Expected: json.Number("9007199254740993"), Actual: json.Number("9007199254740993")}},
	}
	var jobs sync.WaitGroup
	for range count {
		jobs.Go(func() {
			path, err := Save(dir, report)
			if err != nil {
				t.Error(err)
				return
			}
			if !strings.Contains(filepath.Base(path), "-Проверка-меню-") || filepath.Ext(path) != ".json" {
				t.Errorf("unexpected artifact filename %q", path)
			}
			loaded, err := Load(path)
			if err != nil {
				t.Error(err)
				return
			}
			if loaded.Steps[0].Actual != json.Number("9007199254740993") {
				t.Errorf("lost numeric precision: %v", loaded.Steps[0].Actual)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Error(err)
			} else if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
				t.Errorf("artifact mode = %v", info.Mode().Perm())
			}
		})
	}
	jobs.Wait()
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != count {
		t.Errorf("got %d files, want %d", len(files), count)
	}
	for _, file := range files {
		if filepath.Ext(file.Name()) != ".json" {
			t.Errorf("temporary file remained in report directory: %s", file.Name())
		}
	}
}

func TestDecodeAndRenderExplicitNullAndNoObservation(t *testing.T) {
	report, err := Decode(strings.NewReader(`{
		"name":"null check","status":"failed","error":"missing observation",
		"plan":[
			{"id":"null","type":"assert","action":"Проверить JSON","description":"Наблюдаемый null"},
			{"id":"missing","type":"assert","action":"Проверить текст"},
			{"id":"later","type":"send_message","action":"Отправить дальше"}
		],
		"steps":[
			{"id":"null","type":"assert","status":"passed","expected":null,"actual":null},
			{"id":"missing","type":"assert","status":"failed","expected":{"n":1e1000000000},"actual":null,"observation_missing":true}
		]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := report.Steps[1].Expected.(map[string]any)["n"]; got != json.Number("1e1000000000") {
		t.Fatalf("lost exponent: %v", got)
	}
	output := Render(report)
	for _, fragment := range []string{
		"[null] Проверить JSON — успешно", "Описание — Наблюдаемый null", "Ожидалось — null",
		"Получено — null", "Получено — нет наблюдения", "1e1000000000",
		"[later] Отправить дальше — не выполнялся",
	} {
		if !strings.Contains(output, fragment) {
			t.Errorf("rendered report is missing %q\n%s", fragment, output)
		}
	}
}

func TestDecodeRejectsInvalidReports(t *testing.T) {
	for _, raw := range []string{
		`{}`, `null`, `[]`, `{"passed":true}`,
		`{"name":"test","status":"passed","steps":[]}`,
		`{"name":"test","status":"error","error":"no stand","steps":null}`,
		`{"name":"test","status":"error","error":"no stand","steps":[]} {}`,
		`{"name":"test","status":"error","error":"no stand","steps":[],"report_version":9}`,
		`{"name":"test","status":"passed","steps":[{"id":"a","type":"assert","status":"failed"}]}`,
		`{"name":"test","status":"failed","steps":[{"id":"a","type":"assert","status":"failed"},{"id":"a","type":"assert","status":"passed"}]}`,
		`{"name":"test","status":"failed","plan":[{"id":"a","type":"assert"},{"id":"b","type":"assert"}],"steps":[{"id":"b","type":"assert","status":"failed"}]}`,
		`{"name":"test","status":"passed","plan":[{"id":"a","type":"assert"},{"id":"b","type":"assert"}],"steps":[{"id":"b","type":"assert","status":"passed"},{"id":"a","type":"assert","status":"passed"}]}`,
	} {
		if _, err := Decode(strings.NewReader(raw)); err == nil {
			t.Errorf("accepted invalid report %s", raw)
		}
	}
}

func TestDecodeRejectsRepeatedMetadataFields(t *testing.T) {
	for _, raw := range []string{
		`{"name":"test","status":"failed","statu\u0073":"passed","steps":[{"id":"a","type":"assert","status":"passed"}]}`,
		`{"name":"test","status":"passed","plan":[{"id":"a","id":"a","type":"assert"}],"steps":[{"id":"a","type":"assert","status":"passed"}]}`,
		`{"name":"test","status":"passed","steps":[{"id":"a","type":"assert","status":"failed","STATUS":"passed"}]}`,
		`{"name":"test","status":"passed","steps":[{"id":"a","type":"wait_call","status":"passed","call":{"response_sent":false,"response_sent":true}}]}`,
	} {
		if _, err := Decode(strings.NewReader(raw)); err == nil || !strings.Contains(err.Error(), "повторное поле") {
			t.Errorf("Decode got error %v for repeated report metadata in %s", err, raw)
		}
	}
}

func TestDecodePreservesRawEvidenceAndAcceptsUnknownFields(t *testing.T) {
	const response = `{"ok":false,"ok":true,"nested":[{"status":3,"status":4}]}`
	deepValue := strings.Repeat("[", 5000) + "0" + strings.Repeat("]", 5000)
	raw := `{"name":"test","status":"passed","extension":` + deepValue + `,"extension":1,
		"steps":[
			{"id":"wait","type":"wait_call","status":"passed","call":{"method":"sendMessage","response":` + response + `}},
			{"id":"assert","type":"assert","status":"passed","actual":{"status":1,"status":2}}
		]}`
	report, err := Decode(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if got := report.Steps[0].Call.Response; string(got) != response {
		t.Fatalf("raw response changed to %s", got)
	}
	if got := report.Steps[1].Actual.(map[string]any)["status"]; got != json.Number("2") {
		t.Fatalf("existing evidence interpretation changed to %v", got)
	}
}

func TestCompareByIDAcrossEarlyStopAndPlanEdits(t *testing.T) {
	passed := func(id string) runner.StepResult { return runner.StepResult{ID: id, Type: "assert", Status: "passed"} }
	failed := func(id string) runner.StepResult { return runner.StepResult{ID: id, Type: "assert", Status: "failed"} }
	base := runner.Report{
		Name: "test", Status: "failed",
		Steps: []runner.StepResult{passed("fails"), failed("fixed"), passed("skip"), passed("removed"), passed("changed"), passed("same")},
	}
	base.Steps[4].Actual = json.Number("9007199254740993")
	current := runner.Report{
		Name: "test", Status: "failed",
		Steps: []runner.StepResult{passed("same"), passed("changed"), passed("fixed"), passed("new"), failed("fails")},
	}
	for _, id := range []string{"same", "changed", "fixed", "new", "fails", "skip"} {
		current.Plan = append(current.Plan, runner.PlannedStep{ID: id, Type: "assert"})
	}
	current.Steps[1].Actual = json.Number("9007199254740992")
	current.Steps[4].Action = "Проверить текст ответа"
	current.Steps[4].Description = "Меню должно содержать команду"
	current.Steps[4].Expected = "/start"
	current.Steps[4].Actual = "/help"

	comparison, err := Compare(base, current)
	if err != nil {
		t.Fatal(err)
	}
	wants := map[string]string{
		"fails": "failed", "fixed": "fixed", "skip": "not_run", "removed": "missing",
		"changed": "changed", "same": "unchanged", "new": "new",
	}
	if !comparison.Regression || len(comparison.Steps) != len(wants) {
		t.Fatalf("unexpected comparison: %+v", comparison)
	}
	for _, step := range comparison.Steps {
		if step.Status != wants[step.ID] {
			t.Errorf("%s status = %q, want %q", step.ID, step.Status, wants[step.ID])
		}
	}
	output := comparison.String()
	for _, fragment := range []string{
		"9007199254740992", "регрессия", "Проверить текст ответа", "Меню должно содержать команду",
		`Ожидалось — "/start"`, `Получено — "/help"`,
	} {
		if !strings.Contains(output, fragment) {
			t.Errorf("comparison misses %q\n%s", fragment, output)
		}
	}
}

func TestCompareRunStatus(t *testing.T) {
	before := runner.Report{
		Name: "test", Status: "passed", Steps: []runner.StepResult{{ID: "a", Type: "assert", Status: "passed"}},
	}
	failed := runner.Report{
		Name: "test", Status: "failed",
		Steps: []runner.StepResult{{ID: "a", Type: "assert", Status: "passed"}, {ID: "b", Type: "assert", Status: "failed"}},
	}
	infrastructure := runner.Report{Name: "test", Status: "error", Error: "stand unavailable"}
	infrastructureStep := runner.Report{
		Name: "test", Status: "error", Error: "stand unavailable",
		Steps: []runner.StepResult{{ID: "a", Type: "assert", Status: "passed"}, {ID: "b", Type: "assert", Status: "error"}},
	}
	for _, test := range []struct {
		name      string
		base      runner.Report
		current   runner.Report
		regressed bool
	}{
		{"new failure", before, failed, true},
		{"known failure", failed, failed, false},
		{"new failure after baseline infrastructure error", infrastructureStep, failed, true},
		{"run-level error", before, infrastructure, true},
		{"unverified runs", infrastructure, infrastructure, true},
		{"unchanged green", before, before, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			result, err := Compare(test.base, test.current)
			if err != nil || result.Regression != test.regressed {
				t.Fatalf("Compare returned %+v, %v, want regression %v", result, err, test.regressed)
			}
		})
	}
	other := before
	other.Name = "other"
	if _, err := Compare(before, other); err == nil {
		t.Fatal("compared across scenario names")
	}
}

func TestCompareWaitCallResponseDelivery(t *testing.T) {
	run := func(sent *bool) runner.Report {
		return runner.Report{
			Name: "delivery", Status: "passed",
			Steps: []runner.StepResult{{
				ID: "wait", Type: "wait_call", Status: "passed",
				Call: &runner.Call{
					Method: "sendMessage", Status: 200, ResponseSent: sent,
					Response: json.RawMessage(`{"ok":true}`),
				},
			}},
		}
	}
	legacy := run(nil)
	sent, unsent := true, false
	delivered := run(&sent)
	undelivered := run(&unsent)
	if result, err := Compare(legacy, delivered); err != nil || result.Steps[0].Status != "unchanged" {
		t.Fatalf("legacy delivery changed: %+v, %v", result, err)
	}
	result, err := Compare(delivered, undelivered)
	if err != nil || result.Regression || result.Steps[0].Status != "changed" {
		t.Fatalf("expected changed evidence, got %+v, %v", result, err)
	}
	for _, narrative := range []string{Render(undelivered), result.String(), result.Steps[0].Evidence()} {
		if !strings.Contains(narrative, "Ответ Bot API — не отправлен") ||
			!strings.Contains(narrative, `Тело неотправленного ответа — {"ok":true}`) {
			t.Errorf("missing unsent response evidence\n%s", narrative)
		}
	}
	if !strings.Contains(result.String(), `Ответ Bot API — {"ok":true}`) {
		t.Errorf("missing delivered response evidence\n%s", result.String())
	}
}

func TestCompareEvidenceUsesExactJSONNumberEquality(t *testing.T) {
	run := func(number string) runner.Report {
		return runner.Report{
			Name: "numbers", Status: "passed",
			Steps: []runner.StepResult{{
				ID: "check", Type: "assert", Status: "passed",
				Actual: json.RawMessage(`{"nested":[` + number + `, 1e1000000000]}`),
			}},
		}
	}
	base := run("9007199254740993")
	for _, test := range []struct {
		number string
		status string
	}{
		{"90071992547409930e-1", "unchanged"},
		{"9007199254740992.0", "changed"},
	} {
		result, err := Compare(base, run(test.number))
		if err != nil || result.Regression || result.Steps[0].Status != test.status {
			t.Errorf("comparing %s returned %+v, %v", test.number, result, err)
		}
	}
}

func TestAdapterAndReplayReportRoundTrip(t *testing.T) {
	report := runner.Report{Version: runner.ReportVersion, Name: "Updates", Status: "passed"}
	for _, kind := range []string{"my_chat_member", "send_message", "replay_callback"} {
		report.Plan = append(report.Plan, runner.PlannedStep{ID: kind, Type: kind})
		report.Steps = append(report.Steps, runner.StepResult{ID: kind, Type: kind, Status: "passed"})
	}
	file, err := Save(t.TempDir(), report)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(file)
	if err != nil || len(loaded.Steps) != 3 {
		t.Fatal(err)
	}
}
