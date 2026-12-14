package web

import (
	"crypto/rand"
	"net/http"
	"strconv"
	"time"

	"botvane/internal/runner"
)

const manualIdleTimeout = 15 * time.Minute

type manualRun struct {
	id      string
	steps   *runner.StepRun
	timer   *time.Timer
	expires time.Time
}

type manualResponse struct {
	runResponse
	ID   string `json:"id"`
	Done bool   `json:"done"`
}

func (e *editor) startManualRun(w http.ResponseWriter, r *http.Request) {
	content, ok := readDocument(w, r)
	if !ok {
		return
	}
	scenario, err := runner.Parse([]byte(content))
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	steps, err := runner.NewStepRun(e.baseURL, scenario)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	e.manualMu.Lock()
	defer e.manualMu.Unlock()
	select {
	case e.running <- struct{}{}:
	default:
		writeError(w, http.StatusConflict, "Другой сценарий уже выполняется.")
		return
	}
	active := &manualRun{id: rand.Text(), steps: steps}
	e.manual = active
	e.resetManualTimer(active)
	writeJSON(w, http.StatusOK, manualResponse{
		ID: active.id, runResponse: e.manualResult(steps, false),
	})
}

func (e *editor) resetManualTimer(active *manualRun) {
	active.expires = time.Now().Add(manualIdleTimeout)
	if active.timer != nil {
		active.timer.Stop()
	}
	active.timer = time.AfterFunc(manualIdleTimeout, func() {
		e.manualMu.Lock()
		defer e.manualMu.Unlock()
		if e.manual == active && !time.Now().Before(active.expires) {
			e.releaseManualRun(active)
		}
	})
}

func (e *editor) releaseManualRun(active *manualRun) {
	active.timer.Stop()
	active.steps.Close()
	e.manual = nil
	<-e.running
}

func (e *editor) nextManualStep(w http.ResponseWriter, r *http.Request) {
	index, err := strconv.Atoi(r.PathValue("index"))
	if err != nil || index < 0 {
		writeError(w, http.StatusBadRequest, "Укажите номер шага.")
		return
	}
	e.manualMu.Lock()
	defer e.manualMu.Unlock()
	active := e.manual
	if active == nil || active.id != r.PathValue("id") {
		writeError(w, http.StatusNotFound, "Пошаговый запуск завершён или истёк.")
		return
	}
	next := len(active.steps.Report().Steps)
	if index > next {
		writeError(w, http.StatusConflict, "Шаги выполняются по порядку.")
		return
	}
	if index == next {
		active.steps.Next(r.Context())
	}
	done := active.steps.Done()
	if done {
		e.releaseManualRun(active)
	} else {
		e.resetManualTimer(active)
	}
	writeJSON(w, http.StatusOK, manualResponse{
		ID: active.id, Done: done, runResponse: e.manualResult(active.steps, done),
	})
}

func (e *editor) stopManualRun(w http.ResponseWriter, r *http.Request) {
	e.manualMu.Lock()
	defer e.manualMu.Unlock()
	if active := e.manual; active != nil && active.id == r.PathValue("id") {
		e.releaseManualRun(active)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (e *editor) manualResult(steps *runner.StepRun, done bool) runResponse {
	report := steps.Report()
	if !done {
		report.Status = "running"
	}
	return e.runResult(report, done)
}
