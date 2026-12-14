package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHistoryLoadsLegacyReportsAndComparesOnlySelectedScenario(t *testing.T) {
	dir := t.TempDir()
	h, err := HandlerWithReports(t.TempDir(), "http://localhost:0", dir)
	if err != nil {
		t.Fatal(err)
	}
	base := `{"name":"Menu","status":"passed","steps":[{"id":"confirm","type":"assert","status":"passed","expected":9007199254740993,"actual":9007199254740993}]}`
	current := `{"name":"Menu","status":"failed","error":"mismatch","started_at":"2020-03-04T15:00:00Z","steps":[{"id":"confirm","type":"assert","status":"failed","expected":9007199254740993,"actual":9007199254740994}]}`
	writeFile(t, filepath.Join(dir, "old.json"), base)
	writeFile(t, filepath.Join(dir, "candidate.json"), current)
	writeFile(t, filepath.Join(dir, "other.json"), strings.ReplaceAll(base, "Menu", "Other"))
	writeFile(t, filepath.Join(dir, "diff.json"), `{"name":"Menu","steps":[],"regression":true}`)
	if err := os.Symlink(filepath.Join(dir, "old.json"), filepath.Join(dir, "link.json")); err != nil {
		t.Fatal(err)
	}
	get := func(route string, params url.Values, code int) string {
		t.Helper()
		params.Set("scenario", "Menu")
		return call(t, h, "GET", "/api/history"+route+"?"+params.Encode(), "", code).Body.String()
	}
	var list struct {
		Enabled bool
		Runs    []historyEntry
	}
	if err := json.Unmarshal([]byte(get("", url.Values{}, http.StatusOK)), &list); err != nil {
		t.Fatal(err)
	}
	if !list.Enabled || len(list.Runs) != 2 || list.Runs[0].File != "old.json" || list.Runs[1].Status != "failed" {
		t.Fatalf("unexpected history %+v", list)
	}
	params := url.Values{"baseline": {"old.json"}, "current": {"candidate.json"}}
	result := get("/compare", params, http.StatusOK)
	for _, fragment := range []string{`"regression":true`, "[confirm]", "Ожидалось — 9007199254740993", "Получено — 9007199254740994"} {
		if !strings.Contains(result, fragment) {
			t.Fatalf("missing %q in %s", fragment, result)
		}
	}
	params.Set("current", "old.json")
	get("/compare", params, http.StatusBadRequest)
	params.Set("current", "other.json")
	get("/compare", params, http.StatusNotFound)
	get("/run", url.Values{"file": {"link.json"}}, http.StatusNotFound)
	get("/run", url.Values{"file": {"../old.json"}}, http.StatusBadRequest)
	if body := get("/run", url.Values{"file": {"candidate.json"}}, http.StatusOK); !strings.Contains(body, "[confirm]") {
		t.Fatalf("missing step in narrative %s", body)
	}
}

func TestHistoryReflectsImportedReplacedAndRemovedFiles(t *testing.T) {
	dir := t.TempDir()
	h, err := HandlerWithReports(t.TempDir(), "", dir)
	if err != nil {
		t.Fatal(err)
	}
	const report = `{"name":"Menu","status":"passed","steps":[{"id":"open","type":"send_message","status":"passed"}]}`
	run := filepath.Join(dir, "import.json")
	writeFile(t, run, "partial")
	check := func(name string, count int) {
		t.Helper()
		res := call(t, h, "GET", "/api/history?scenario="+name, "", http.StatusOK)
		var history struct{ Runs []historyEntry }
		if err := json.Unmarshal(res.Body.Bytes(), &history); err != nil || len(history.Runs) != count {
			t.Fatalf("history for %s: %s (%v)", name, res.Body, err)
		}
	}
	check("Menu", 0)
	writeFile(t, run, report)
	check("Menu", 1)
	check("Menu", 1)
	replacement := filepath.Join(dir, ".temporary")
	writeFile(t, replacement, strings.Replace(report, "Menu", "Test", 1))
	if err := os.Rename(replacement, run); err != nil {
		t.Fatal(err)
	}
	check("Menu", 0)
	check("Test", 1)
	if err := os.Remove(run); err != nil {
		t.Fatal(err)
	}
	check("Test", 0)
}

func BenchmarkHistoryList(b *testing.B) {
	dir := b.TempDir()
	body := fmt.Sprintf(`{"name":"Menu","status":"passed","steps":[{"id":"open","type":"assert","status":"passed","actual":"%s"}]}`, strings.Repeat("x", 16384))
	for i := 0; i < 100; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("run-%d.json", i)), []byte(body), 0o600); err != nil {
			b.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		b.Fatal(err)
	}
	defer root.Close()
	for _, name := range []string{"cold", "warm"} {
		b.Run(name, func(b *testing.B) {
			var index historyIndex
			if _, err := index.list(b.Context(), root, "Menu"); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				if name == "cold" {
					index.files = nil
				}
				if entries, err := index.list(b.Context(), root, "Menu"); err != nil || len(entries) != 100 {
					b.Fatalf("history: %d entries, %v", len(entries), err)
				}
			}
		})
	}
}
