package web

import (
	"context"
	"encoding/json"
	"net/http"
	"os"

	"botvane/internal/runner"
)

type suiteEvent struct {
	Files []string    `json:"files,omitempty"`
	Entry *suiteEntry `json:"entry,omitempty"`
	Error string      `json:"error,omitempty"`
	Done  bool        `json:"done,omitempty"`
}

type suiteEntry struct {
	File          string         `json:"file"`
	Name          string         `json:"name,omitempty"`
	Status        string         `json:"status"`
	StepNumber    int            `json:"step_number,omitempty"`
	Step          string         `json:"step,omitempty"`
	Action        string         `json:"action,omitempty"`
	Error         string         `json:"error,omitempty"`
	ArtifactURL   string         `json:"artifact_url,omitempty"`
	ArtifactError string         `json:"artifact_error,omitempty"`
	Report        *runner.Report `json:"report,omitempty"`
	StepEvidence  []stepEvidence `json:"step_evidence,omitempty"`
}

func (e *editor) suite(w http.ResponseWriter, r *http.Request) {
	dir, err := e.openDir()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Не удалось открыть каталог сценариев.")
		return
	}
	defer dir.Close()
	files, err := scenarioFiles(dir)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Не удалось прочитать список сценариев.")
		return
	}
	if len(files) == 0 {
		writeError(w, http.StatusUnprocessableEntity, "В каталоге нет сценариев.")
		return
	}
	select {
	case e.running <- struct{}{}:
		defer func() { <-e.running }()
	default:
		writeError(w, http.StatusConflict, "Другой сценарий уже выполняется.")
		return
	}

	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	encoder := json.NewEncoder(w)
	stream := http.NewResponseController(w)
	send := func(event suiteEvent) bool {
		return r.Context().Err() == nil && encoder.Encode(event) == nil && stream.Flush() == nil
	}
	if !send(suiteEvent{Files: files}) {
		return
	}
	ctx, end := runner.BeginSuite(r.Context())
	defer end()
	for _, file := range files {
		if !send(suiteEvent{Entry: &suiteEntry{File: file, Status: "running"}}) {
			return
		}
		entry := e.runSuiteFile(runner.WithCaseFile(ctx, file), dir, file)
		if !send(suiteEvent{Entry: &entry}) {
			return
		}
	}
	if err := end(); err != nil {
		send(suiteEvent{Error: err.Error()})
		return
	}
	send(suiteEvent{Done: true})
}

func (e *editor) runSuiteFile(ctx context.Context, dir *os.Root, file string) suiteEntry {
	entry := suiteEntry{File: file, Status: "error"}
	data, err := readScenario(dir, file)
	if err != nil {
		entry.Error = "Не удалось прочитать YAML-файл."
		return entry
	}
	entry.Name = readScenarioMetadata(data).Name
	scenario, err := runner.Parse(data)
	if err != nil {
		entry.Error = err.Error()
		return entry
	}
	report := e.run(ctx, e.baseURL, scenario)
	entry.Name, entry.Status, entry.Error = scenario.Name, report.Status, report.Error
	entry.Report, entry.StepEvidence = &report, runStepEvidence(report.Steps)
	for i, step := range report.Steps {
		if step.Status == "failed" || step.Status == "error" {
			entry.StepNumber, entry.Step, entry.Action = i+1, step.ID, step.Action
			if step.Error != "" {
				entry.Error = step.Error
			}
			break
		}
	}
	_, entry.ArtifactURL, entry.ArtifactError = e.saveReport(report)
	return entry
}
