package web

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"botvane/internal/reporting"
	"botvane/internal/runner"
)

const scenario = `schema_version: 2
name: Test scenario
steps:
  - id: start
    type: send_message
    text: /start
`

func TestEditorFiles(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a.yml"), scenario)
	writeFile(t, filepath.Join(dir, "ignored.txt"), "")
	if err := os.Mkdir(filepath.Join(dir, "directory.yaml"), 0o755); err != nil {
		t.Fatal(err)
	}
	h := editorHandler(t, dir, "")

	res := call(t, h, "GET", "/api/scenarios", "", http.StatusOK)
	var list struct{ Files []string }
	if err := json.Unmarshal(res.Body.Bytes(), &list); err != nil || !reflect.DeepEqual(list.Files, []string{"a.yml"}) {
		t.Fatalf("invalid scenario list: %s (%v)", res.Body, err)
	}

	const draft = "steps: ["
	path := "/api/scenarios?" + url.Values{"name": {"меню.yaml"}}.Encode()
	call(t, h, "PUT", path, draft, http.StatusNotFound)
	call(t, h, "POST", path, draft, http.StatusCreated)
	call(t, h, "POST", path, scenario, http.StatusConflict)
	assertContent(t, call(t, h, "GET", path, "", http.StatusOK), draft)
	call(t, h, "PUT", path, scenario, http.StatusNoContent)
	assertContent(t, call(t, h, "GET", path, "", http.StatusOK), scenario)
}

func TestEditorListsScenarioMetadata(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a.yaml"), "name: Название\ndescription: |-\n  Первая строка\n  Вторая строка\nsteps: []\n")
	writeFile(t, filepath.Join(dir, "b.yaml"), "steps: [")
	h := editorHandler(t, dir, "")

	response := call(t, h, "GET", "/api/scenarios", "", http.StatusOK)
	var list struct {
		Files    []string
		Metadata map[string]scenarioMetadata
	}
	if err := json.Unmarshal(response.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(list.Files, []string{"a.yaml", "b.yaml"}) ||
		list.Metadata["a.yaml"] != (scenarioMetadata{Name: "Название", Description: "Первая строка\nВторая строка"}) ||
		list.Metadata["b.yaml"] != (scenarioMetadata{}) {
		t.Fatalf("unexpected scenario catalog: %s", response.Body)
	}
}

func TestEditorRestrictsPathsAndOrigins(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.yaml")
	writeFile(t, outside, "outside")
	if err := os.Symlink(outside, filepath.Join(dir, "link.yaml")); err != nil {
		t.Fatal(err)
	}
	h := editorHandler(t, dir, "")
	link := "/api/scenarios?name=link.yaml"
	call(t, h, "GET", "/api/scenarios?name=..%2Foutside.yaml", "", http.StatusBadRequest)
	call(t, h, "GET", "/api/scenarios?name=..%5Coutside.yaml", "", http.StatusBadRequest)
	call(t, h, "GET", link, "", http.StatusNotFound)
	call(t, h, "PUT", link, scenario, http.StatusNotFound)
	call(t, h, "POST", link, scenario, http.StatusConflict)
	if data, err := os.ReadFile(outside); err != nil || string(data) != "outside" {
		t.Fatalf("outside scenario changed: %q, %v", data, err)
	}
	if res := call(t, h, "GET", "/api/scenarios", "", http.StatusOK); strings.Contains(res.Body.String(), "link.yaml") {
		t.Fatalf("a symlink appeared in the list: %s", res.Body)
	}

	for _, test := range []struct {
		name      string
		authority string
		origin    string
		fetchSite string
		status    int
	}{
		{"same origin", "127.0.0.1:8080", "http://127.0.0.1:8080", "same-origin", http.StatusCreated},
		{"different port", "127.0.0.1:8080", "http://127.0.0.1:8081", "", http.StatusForbidden},
		{"different site", "127.0.0.1:8080", "", "cross-site", http.StatusForbidden},
		{"opaque origin", "127.0.0.1:8080", "null", "", http.StatusForbidden},
		{"rebound host", "example.com", "http://example.com", "same-origin", http.StatusForbidden},
	} {
		t.Run(test.name, func(t *testing.T) {
			req := newRequest("POST", "/api/scenarios?name=local.yaml", scenario)
			req.Host = test.authority
			req.Header.Set("Origin", test.origin)
			req.Header.Set("Sec-Fetch-Site", test.fetchSite)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			assertStatus(t, rec, test.status)
		})
	}
}

func TestEditorRejectsDirectoryReplacement(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "scenarios")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	h := editorHandler(t, dir, "")
	if err := os.Rename(dir, filepath.Join(base, "previous")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), dir); err != nil {
		t.Fatal(err)
	}
	call(t, h, "GET", "/api/scenarios", "", http.StatusInternalServerError)
	call(t, h, "POST", "/api/scenarios?name=outside.yaml", scenario, http.StatusInternalServerError)
}

func TestEditorAssetsAndValidation(t *testing.T) {
	h := editorHandler(t, t.TempDir(), "")
	for path, contentType := range map[string]string{
		"/":               "text/html",
		"/style.css":      "text/css",
		"/editor.js":      "text/javascript",
		"/builder.js":     "text/javascript",
		"/chat.js":        "text/javascript",
		"/vendor/yaml.js": "text/javascript",
		"/chat.css":       "text/css",
		"/builder.css":    "text/css",
	} {
		res := call(t, h, "GET", path, "", http.StatusOK)
		if !strings.HasPrefix(res.Header().Get("Content-Type"), contentType) || res.Body.Len() == 0 {
			t.Fatalf("missing asset %s (%s)", path, res.Header().Get("Content-Type"))
		}
	}
	call(t, h, "GET", "/missing", "", http.StatusNotFound)
	call(t, h, "POST", "/api/validate", scenario, http.StatusNoContent)
	call(t, h, "POST", "/api/validate", "steps: [", http.StatusUnprocessableEntity)
	call(t, h, "POST", "/api/run", "steps: [", http.StatusUnprocessableEntity)
	call(t, h, "POST", "/api/validate", strings.Repeat("x", maxScenarioBytes+1), http.StatusRequestEntityTooLarge)

	req := httptest.NewRequest("POST", "http://localhost/api/validate", strings.NewReader(scenario))
	req.Header.Set("Content-Type", "text/plain")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	assertStatus(t, rec, http.StatusUnsupportedMediaType)
}

func TestEditorDescribesUnsavedDraftWithoutRunning(t *testing.T) {
	draft := `schema_version: 2
name: Draft
variables:
  payload: '/menu # visible'
steps:
  - id: menu
    type: send_message
    description: Open the menu
    text: '{{payload}}'
`
	dir := t.TempDir()
	reportsDir := filepath.Join(dir, "reports")
	h, err := newHandlerWithReports(dir, "", reportsDir, func(context.Context, string, *runner.Scenario) runner.Report {
		t.Fatal("preview executed a scenario")
		return runner.Report{}
	})
	if err != nil {
		t.Fatal(err)
	}
	res := call(t, h, "POST", "/api/describe", draft, http.StatusOK)
	var preview struct{ Narrative string }
	parsed, err := runner.Parse([]byte(draft))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(res.Body.Bytes(), &preview); err != nil || preview.Narrative != runner.Describe(parsed) ||
		!strings.Contains(preview.Narrative, `"/menu # visible"`) || !strings.Contains(preview.Narrative, "Open the menu") {
		t.Fatalf("unexpected preview: %s (%v)", res.Body, err)
	}
	call(t, h, "POST", "/api/describe", "steps: [", http.StatusUnprocessableEntity)
	call(t, h, "POST", "/api/describe", strings.Replace(draft, "{{payload}}", "{{unknown}}", 1), http.StatusUnprocessableEntity)
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("preview created files: %v (%v)", entries, err)
	}
}

func TestEditorSavesAndDownloadsRunReport(t *testing.T) {
	report := runner.Report{
		Name:   "Черновик",
		Status: "failed",
		Steps: []runner.StepResult{
			{ID: "start", Type: "assert", Status: "failed", Expected: "Ожидаемый текст", Actual: "Полученный текст"},
		},
	}
	dir := t.TempDir()
	reportsDir := filepath.Join(dir, "reports")
	run := func(context.Context, string, *runner.Scenario) runner.Report { return report }
	h, err := newHandlerWithReports(dir, "", reportsDir, run)
	if err != nil {
		t.Fatal(err)
	}
	res := call(t, h, "POST", "/api/run", scenario, http.StatusOK)
	var result runResponse
	if err := json.Unmarshal(res.Body.Bytes(), &result); err != nil || result.Status != "failed" ||
		result.Narrative != reporting.Render(report) || result.ArtifactError != "" ||
		filepath.Dir(result.ArtifactPath) != reportsDir || len(result.Steps) != 1 {
		t.Fatalf("unexpected run response: %s (%v)", res.Body, err)
	}
	file, err := os.ReadFile(result.ArtifactPath)
	if err != nil {
		t.Fatal(err)
	}
	download := call(t, h, "GET", result.ArtifactURL, "", http.StatusOK)
	if !bytes.Equal(download.Body.Bytes(), file) || !strings.HasPrefix(download.Header().Get("Content-Disposition"), "attachment;") {
		t.Fatalf("incorrect download: %s", download.Body)
	}
	call(t, h, "GET", "/api/reports/..%2F"+url.PathEscape(filepath.Base(result.ArtifactPath)), "", http.StatusNotFound)
	outside := filepath.Join(dir, "outside.json")
	writeFile(t, outside, "{}")
	if err := os.Remove(result.ArtifactPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, result.ArtifactPath); err != nil {
		t.Fatal(err)
	}
	call(t, h, "GET", result.ArtifactURL, "", http.StatusNotFound)

	for _, path := range []string{"", outside} {
		h, err := newHandlerWithReports(dir, "", path, run)
		if err != nil {
			t.Fatal(err)
		}
		res := call(t, h, "POST", "/api/run", scenario, http.StatusOK)
		var result runResponse
		if err := json.Unmarshal(res.Body.Bytes(), &result); err != nil || result.Status != "failed" ||
			result.Narrative != reporting.Render(report) || result.ArtifactURL != "" || result.ArtifactPath != "" ||
			(result.ArtifactError != "") != (path != "") {
			t.Fatalf("unexpected run response with reports path %q: %s (%v)", path, res.Body, err)
		}
	}
}

func TestEditorRunsOneScenarioAtATime(t *testing.T) {
	arrived := make(chan struct{})
	release := make(chan struct{})
	var started atomic.Bool
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	h, err := newHandler(t.TempDir(), "http://localhost:18790", func(_ context.Context, base string, scenario *runner.Scenario) runner.Report {
		if !started.Swap(true) {
			close(arrived)
			<-release
		}
		return runner.Report{Name: scenario.Name, Status: "error", Error: "stand unavailable at " + base}
	})
	if err != nil {
		t.Fatal(err)
	}

	finished := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, newRequest("POST", "/api/run", scenario))
		finished <- rec
	}()

	select {
	case <-arrived:
	case res := <-finished:
		t.Fatalf("scenario failed before invoking runner: %s", res.Body)
	case <-time.After(5 * time.Second):
		t.Fatal("handler did not invoke runner")
	}

	call(t, h, "POST", "/api/run", scenario, http.StatusConflict)
	close(release)
	select {
	case res := <-finished:
		assertStatus(t, res, http.StatusOK)
		var report struct{ Name, Status, Error string }
		if err := json.Unmarshal(res.Body.Bytes(), &report); err != nil || report.Name != "Test scenario" || report.Status != "error" ||
			report.Error != "stand unavailable at http://localhost:18790" {
			t.Fatalf("unexpected report: %s (%v)", res.Body, err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("handler did not return the report")
	}
	call(t, h, "POST", "/api/run", scenario, http.StatusOK)
}

func editorHandler(t *testing.T, dir, baseURL string) http.Handler {
	t.Helper()
	h, err := HandlerWithReports(dir, baseURL, "")
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func newHandler(dir, baseURL string, run func(context.Context, string, *runner.Scenario) runner.Report) (http.Handler, error) {
	return newHandlerWithReports(dir, baseURL, "", run)
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func newRequest(method, path, content string) *http.Request {
	body, err := json.Marshal(document{Content: &content})
	if err != nil {
		panic(err)
	}
	r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(string(body)))
	r.Header.Set("Content-Type", "application/json")
	return r
}

func call(t *testing.T, h http.Handler, method, path, content string, expected int) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newRequest(method, path, content))
	assertStatus(t, rec, expected)
	return rec
}

func assertStatus(t *testing.T, rec *httptest.ResponseRecorder, expected int) {
	t.Helper()
	if rec.Code != expected {
		t.Fatalf("status %d, want %d: %s", rec.Code, expected, rec.Body)
	}
}

func assertContent(t *testing.T, rec *httptest.ResponseRecorder, expected string) {
	t.Helper()
	var doc document
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil || doc.Content == nil || *doc.Content != expected {
		t.Fatalf("unexpected document: %s (%v)", rec.Body, err)
	}
}

func TestEditorConditionalSavePreservesOtherTabChanges(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "shared.yaml")
	writeFile(t, path, scenario)
	h := editorHandler(t, dir, "")
	const route = "/api/scenarios?name=shared.yaml"
	res := call(t, h, "GET", route, "", http.StatusOK)
	var doc document
	if err := json.Unmarshal(res.Body.Bytes(), &doc); err != nil || doc.Revision == "" || doc.Revision != res.Header().Get("ETag") {
		t.Fatalf("document revision: %s (%v)", res.Body, err)
	}
	type outcome struct {
		content  string
		code     int
		revision string
	}
	outcomes := make(chan outcome, 2)
	for _, content := range []string{"first edit", "second edit"} {
		go func() {
			req := newRequest("PUT", route, content)
			req.Header.Set("If-Match", doc.Revision)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			outcomes <- outcome{content, rec.Code, rec.Header().Get("ETag")}
		}()
	}
	winner, stale := <-outcomes, <-outcomes
	if winner.code != http.StatusNoContent {
		winner, stale = stale, winner
	}
	if winner.code != http.StatusNoContent || winner.revision == doc.Revision || stale.code != http.StatusPreconditionFailed {
		t.Fatalf("unexpected saves %+v and %+v", winner, stale)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != winner.content || contentRevision(data) != winner.revision {
		t.Fatalf("stored %q (%v), expected %+v", data, err, winner)
	}
}
