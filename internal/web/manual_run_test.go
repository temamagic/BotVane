package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestManualRunAdvancesOnlyOnRequest(t *testing.T) {
	var messages atomic.Int32
	upstream := http.NewServeMux()
	upstream.HandleFunc("GET /sim/outbox/count", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]int{"count": 0})
	})
	upstream.HandleFunc("POST /sim/message", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]int32{"message_id": messages.Add(1)})
	})
	sim := httptest.NewServer(upstream)
	defer sim.Close()
	h := editorHandler(t, t.TempDir(), sim.URL)
	twoSteps := scenario + "  - id: second\n    type: send_message\n    text: second\n"

	start := call(t, h, "POST", "/api/step-run", twoSteps, http.StatusOK)
	var result manualResponse
	if err := json.Unmarshal(start.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.ID == "" || result.Done || len(result.Steps) != 0 || messages.Load() != 0 {
		t.Fatalf("unexpected start: %s", start.Body)
	}
	path := "/api/step-run/" + result.ID
	call(t, h, "POST", "/api/run", scenario, http.StatusConflict)
	call(t, h, "POST", path+"/1", "", http.StatusConflict)
	call(t, h, "POST", path+"/0", "", http.StatusOK)
	call(t, h, "POST", path+"/0", "", http.StatusOK)
	if messages.Load() != 1 {
		t.Fatalf("first step sent %d messages", messages.Load())
	}
	finish := call(t, h, "POST", path+"/1", "", http.StatusOK)
	if err := json.Unmarshal(finish.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if !result.Done || len(result.Steps) != 2 || result.Status != "passed" || messages.Load() != 2 {
		t.Fatalf("unexpected finish: %s", finish.Body)
	}
	call(t, h, "POST", path+"/1", "", http.StatusNotFound)
	call(t, h, "POST", "/api/run", scenario, http.StatusOK)
}
