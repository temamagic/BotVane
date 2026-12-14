package web

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"botvane/internal/reporting"
	"botvane/internal/runner"
)

type historyEntry struct {
	File   string    `json:"file"`
	Date   time.Time `json:"date"`
	Status string    `json:"status"`
}

func validHistoryFile(name string) bool {
	return filepath.IsLocal(name) && !strings.ContainsAny(name, "/\\:") &&
		!strings.ContainsFunc(name, unicode.IsControl) && strings.EqualFold(filepath.Ext(name), ".json")
}

type indexedRun struct {
	info     fs.FileInfo
	scenario string
	entry    historyEntry
}

// Keep only metadata. Opening a run or comparing two runs still reads the actual files.
type historyIndex struct {
	mu    sync.Mutex
	files map[string]indexedRun
}

func (index *historyIndex) list(ctx context.Context, dir *os.Root, scenario string) ([]historyEntry, error) {
	index.mu.Lock()
	defer index.mu.Unlock()
	files, err := fs.ReadDir(dir.FS(), ".")
	if err != nil {
		return nil, err
	}
	next := make(map[string]indexedRun, len(files))
	entries := []historyEntry{}
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !file.Type().IsRegular() || !validHistoryFile(file.Name()) {
			continue
		}
		info, err := file.Info()
		if err != nil {
			continue
		}
		cached, ok := index.files[file.Name()]
		if !ok || !os.SameFile(cached.info, info) || cached.info.Size() != info.Size() ||
			!cached.info.ModTime().Equal(info.ModTime()) || cached.info.Mode() != info.Mode() {
			f, opened, err := openRegularFile(dir, file.Name())
			if err != nil {
				continue
			}
			report, err := reporting.Decode(f)
			f.Close()
			cached = indexedRun{info: opened}
			if err == nil {
				date := report.StartedAt
				if date.IsZero() {
					date = opened.ModTime()
				}
				cached.scenario = report.Name
				cached.entry = historyEntry{file.Name(), date, report.Status}
			}
		}
		next[file.Name()] = cached
		if cached.scenario == scenario {
			entries = append(entries, cached.entry)
		}
	}
	index.files = next
	slices.SortFunc(entries, func(a, b historyEntry) int {
		return cmp.Or(b.Date.Compare(a.Date), strings.Compare(b.File, a.File))
	})
	return entries, nil
}

func (e *editor) history(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	scenario := query.Get("scenario")
	if strings.TrimSpace(scenario) == "" {
		writeError(w, http.StatusBadRequest, "Укажите имя сценария.")
		return
	}
	list := r.URL.Path == "/api/history"
	entries := []historyEntry{}
	if e.reportsDir == "" {
		if list {
			writeJSON(w, http.StatusOK, map[string]any{"enabled": false, "runs": entries})
		} else {
			writeError(w, http.StatusNotFound, "Сохранение отчётов отключено.")
		}
		return
	}
	dir, err := os.OpenRoot(e.reportsDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			if list {
				writeJSON(w, http.StatusOK, map[string]any{"enabled": true, "runs": entries})
			} else {
				writeError(w, http.StatusNotFound, "Отчёт не найден.")
			}
		} else {
			writeError(w, http.StatusInternalServerError, "Не удалось открыть каталог отчётов.")
		}
		return
	}
	defer dir.Close()
	if list {
		entries, err := e.historyFiles.list(r.Context(), dir, scenario)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Не удалось прочитать историю.")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"enabled": true, "runs": entries})
		return
	}

	read := func(name string) (runner.Report, bool) {
		if !validHistoryFile(name) {
			writeError(w, http.StatusBadRequest, "Некорректное имя отчёта.")
			return runner.Report{}, false
		}
		f, _, err := openRegularFile(dir, name)
		if err != nil {
			writeError(w, http.StatusNotFound, "Отчёт этого сценария не найден.")
			return runner.Report{}, false
		}
		defer f.Close()
		report, err := reporting.Decode(f)
		if err != nil || report.Name != scenario {
			writeError(w, http.StatusNotFound, "Отчёт этого сценария не найден.")
		}
		return report, err == nil && report.Name == scenario
	}
	if r.URL.Path == "/api/history/run" {
		if report, ok := read(query.Get("file")); ok {
			writeJSON(w, http.StatusOK, e.runResult(report, false))
		}
		return
	}
	if query.Get("baseline") == query.Get("current") {
		writeError(w, http.StatusBadRequest, "Выберите два разных прогона.")
		return
	}
	base, ok := read(query.Get("baseline"))
	if !ok {
		return
	}
	current, ok := read(query.Get("current"))
	if !ok {
		return
	}
	comparison, err := reporting.Compare(base, current)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	type step struct {
		Heading    string `json:"heading"`
		Evidence   string `json:"evidence"`
		Regression bool   `json:"regression"`
	}
	rows := make([]step, 0, len(comparison.Steps))
	for _, change := range comparison.Steps {
		rows = append(rows, step{change.Heading(), change.Evidence(), change.Regression})
	}
	writeJSON(w, http.StatusOK, map[string]any{"regression": comparison.Regression,
		"baseline_error": comparison.BaselineError, "current_error": comparison.CurrentError, "steps": rows})
}
