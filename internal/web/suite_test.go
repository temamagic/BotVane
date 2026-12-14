package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"botvane/internal/runner"
)

func TestWebSuiteContinuesAfterFailures(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a.yaml"), scenario)
	writeFile(t, filepath.Join(dir, "b.yaml"), "steps: [")
	writeFile(t, filepath.Join(dir, "c.yml"), strings.Replace(scenario, "Test scenario", "Last scenario", 1))
	writeFile(t, filepath.Join(dir, "ignored.txt"), scenario)

	var ran []string
	h, err := newHandlerWithReports(dir, "", "", func(_ context.Context, _ string, sc *runner.Scenario) runner.Report {
		ran = append(ran, sc.Name)
		if len(ran) == 1 {
			return runner.Report{Name: sc.Name, Status: "failed", Steps: []runner.StepResult{
				{ID: "start", Status: "passed"},
				{ID: "reply", Action: "Ожидать ответ", Status: "failed", Error: "тайм-аут"},
			}}
		}
		return runner.Report{Name: sc.Name, Status: "passed"}
	})
	if err != nil {
		t.Fatal(err)
	}
	res := call(t, h, "POST", "/api/suite", "", http.StatusOK)
	decoder := json.NewDecoder(res.Body)
	type event struct {
		Files []string
		Entry struct {
			File, Status, Error, Step string
			StepNumber                int `json:"step_number"`
		}
		Done bool
	}
	var events []event
	for {
		var next event
		if err := decoder.Decode(&next); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		events = append(events, next)
	}
	if len(events) != 8 || !events[7].Done || !reflect.DeepEqual(events[0].Files, []string{"a.yaml", "b.yaml", "c.yml"}) {
		t.Fatalf("unexpected events: %+v", events)
	}
	failure, invalid, success := events[2].Entry, events[4].Entry, events[6].Entry
	if failure.File != "a.yaml" || failure.Status != "failed" || failure.Step != "reply" ||
		failure.StepNumber != 2 || failure.Error != "тайм-аут" ||
		invalid.File != "b.yaml" || invalid.Status != "error" || invalid.Error == "" || invalid.Step != "" ||
		success.File != "c.yml" || success.Status != "passed" ||
		!reflect.DeepEqual(ran, []string{"Test scenario", "Last scenario"}) {
		t.Fatalf("unexpected results: %+v; ran %v", events, ran)
	}
}
