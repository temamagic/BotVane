package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"botvane/internal/runner"
)

func TestCoverageRequiresConfiguredProbe(t *testing.T) {
	h, err := HandlerWithReports(t.TempDir(), "http://127.0.0.1:18790", "")
	if err != nil {
		t.Fatal(err)
	}
	probe := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var param struct{ ID string }
		if r.URL.Path != "/fixture/coverage" || r.Method != "POST" || r.Header.Get("X-BotVane-Fixture") != "scenario" || json.NewDecoder(r.Body).Decode(&param) != nil || param.ID != "run1" {
			t.Errorf("wrong coverage request: %v %v", r.URL, param)
		}
		w.Write([]byte(`{"files":[],"cases":[]}`))
	}))
	defer probe.Close()
	ctx, err := runner.WithFixture(context.Background(), probe.URL)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct {
		path       string
		configured bool
		status     int
		want       string
	}{
		{"/coverage", false, 200, "coverage.js"},
		{"/api/coverage", false, 503, "-fixture-url"},
		{"/api/coverage?id=../x", true, 503, "ID"},
		{"/api/coverage?id=run1", true, 200, `"files":[]`},
	} {
		r := httptest.NewRequest("GET", "http://127.0.0.1"+item.path, nil)
		if item.configured {
			r = r.WithContext(ctx)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != item.status || !strings.Contains(w.Body.String(), item.want) {
			t.Errorf("%s: %d %s", item.path, w.Code, w.Body.String())
		}
	}
}
