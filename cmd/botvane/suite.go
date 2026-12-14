package main

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"botvane/internal/runner"
)

type variableFlags map[string]string

func (v variableFlags) String() string { return "name=value" }
func (v variableFlags) Set(arg string) error {
	key, value, ok := strings.Cut(arg, "=")
	if !ok || key == "" {
		return fmt.Errorf("ожидается name=value")
	}
	v[key] = value
	return nil
}

// Collect direct .yaml/.yml children in filename order, preserving explicit argument order.
func suiteFiles(args []string) ([]string, error) {
	var paths []string
	seen := map[string]bool{}
	add := func(path string) error {
		key, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		if !seen[key] {
			paths = append(paths, path)
			seen[key] = true
		}
		return nil
	}
	for _, path := range args {
		info, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			if err := add(path); err != nil {
				return nil, err
			}
			continue
		}
		entries, err := os.ReadDir(path)
		if err != nil {
			return nil, err
		}
		found := false
		for _, entry := range entries {
			ext := strings.ToLower(filepath.Ext(entry.Name()))
			if !entry.Type().IsRegular() || (ext != ".yaml" && ext != ".yml") {
				continue
			}
			found = true
			if err := add(filepath.Join(path, entry.Name())); err != nil {
				return nil, err
			}
		}
		if !found {
			return nil, fmt.Errorf("%s: в каталоге нет файлов YAML", path)
		}
	}
	return paths, nil
}

type suiteEntry struct {
	APIFailures   int    `json:"api_failure_count,omitempty"`
	StrictAPI     bool   `json:"strict_api,omitempty"`
	File          string `json:"file"`
	Name          string `json:"name,omitempty"`
	Status        string `json:"status"`
	Artifact      string `json:"artifact,omitempty"`
	ArtifactError string `json:"artifact_error,omitempty"`
	Error         string `json:"error,omitempty"`
}

type suiteOutput struct {
	Status    string       `json:"status"`
	Scenarios []suiteEntry `json:"scenarios"`
	Error     string       `json:"error,omitempty"`
}

type suiteCase struct {
	file     string
	scenario *runner.Scenario
	err      error
}

// Resolve a suite's shared inputs across its files before sending the first action.
func prepareSuite(files []string, vars map[string]string) ([]suiteCase, error) {
	cases := make([]suiteCase, 0, len(files))
	unused := maps.Clone(vars)
	allValid := true
	for _, file := range files {
		item := suiteCase{file: file}
		data, err := readScenarioData(file)
		if err == nil {
			var used []string
			item.scenario, used, err = runner.ParseForSuite(data, vars)
			for _, name := range used {
				delete(unused, name)
			}
		}
		if err != nil {
			item.err = fmt.Errorf("%s: %w", file, err)
			allValid = false
		}
		cases = append(cases, item)
	}
	if len(unused) > 0 {
		// With invalid YAML an unused name may belong to a broken case. Return
		// its diagnostic as well and do not start a partially resolved suite.
		keys := slices.Sorted(maps.Keys(unused))
		if !allValid {
			for _, item := range cases {
				if item.err != nil {
					return nil, fmt.Errorf("%w (неразрешённые параметры набора: %s)", item.err, strings.Join(keys, ", "))
				}
			}
		}
		return nil, fmt.Errorf("параметры не используются в наборе: %s", strings.Join(keys, ", "))
	}
	return cases, nil
}

func runSuite(ctx context.Context, args []string, base, dir string, vars map[string]string, format string, out, errOut io.Writer) int {
	files, err := suiteFiles(args)
	if err != nil {
		return suiteDiagnostic(err, format, out, errOut)
	}
	entries := make([]suiteEntry, 0, len(files))
	code := 0
	cases, err := prepareSuite(files, vars)
	if err != nil {
		return suiteDiagnostic(err, format, out, errOut)
	}
	ctx, end := runner.BeginSuite(ctx)
	defer end()
	for _, item := range cases {
		file, sc, err := item.file, item.scenario, item.err
		result := runOutput{}
		status := 2
		switch {
		case ctx.Err() != nil:
			result.Report = runner.Report{Name: file, Status: "skipped", Error: ctx.Err().Error()}
		case err != nil:
			result.Report = runner.Report{Name: file, Status: "error", Error: err.Error()}
		default:
			result, status = runOne(runner.WithCaseFile(ctx, filepath.Base(file)), sc, base, dir)
		}
		entry := suiteEntry{
			File: file, Name: result.Name, Status: result.Status,
			APIFailures: result.Report.APIFailureCount(), StrictAPI: result.Report.StrictAPI,
			Artifact: result.Artifact, ArtifactError: result.ArtifactError, Error: result.Error,
		}
		if result.ArtifactError != "" {
			entry.Status = "error"
			if entry.Error == "" {
				entry.Error = "Ошибка записи отчёта: " + result.ArtifactError
			}
		}
		entries = append(entries, entry)
		code = max(code, status)
		if format == "text" {
			if _, err := fmt.Fprintln(out, file); err != nil {
				return outputCode(err, errOut, 2)
			}
			if err := printRun(out, errOut, result); err != nil {
				return outputCode(err, errOut, 2)
			}
		}
	}
	if err := end(); err != nil {
		if format == "json" {
			return outputCode(writeJSON(out, suiteOutput{Status: "error", Scenarios: entries, Error: err.Error()}), errOut, 2)
		}
		return suiteDiagnostic(err, format, out, errOut)
	}
	statusText := []string{"passed", "failed", "error"}[code]
	if format == "json" {
		return outputCode(writeJSON(out, suiteOutput{Status: statusText, Scenarios: entries}), errOut, code)
	}
	_, err = fmt.Fprintf(out, "Сценариев: %d · %s\n", len(entries), statusText)
	return outputCode(err, errOut, code)
}

func suiteDiagnostic(err error, format string, out, errOut io.Writer) int {
	if format == "json" {
		result := suiteOutput{Status: "error", Scenarios: []suiteEntry{}, Error: err.Error()}
		return outputCode(writeJSON(out, result), errOut, 2)
	}
	return diagnostic("suite", err, format, out, errOut)
}
