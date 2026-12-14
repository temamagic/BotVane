package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"botvane/internal/reporting"
	"botvane/internal/runner"
	"botvane/schema"
)

const usage = `BotVane — сценарии для Telegram Bot API

  botvane schema
  botvane validate [-format text|json] [-var key=value] FILE
  botvane describe [-format text|json] [-var key=value] FILE
  botvane run [-strict-api] [-url URL] [-fixture-url URL] [-format text|json] [-reports-dir DIR] [-var key=value] FILE
  botvane suite [-strict-api] [-url URL] [-fixture-url URL] [-format text|json] [-reports-dir DIR] [-var key=value] FILE_OR_DIR...
  botvane report [-format text|json] REPORT.json
  botvane compare [-format text|json] BASELINE.json CURRENT.json` + guiUsage + `

По умолчанию TGFAKE_URL=http://127.0.0.1:18790 и BOTVANE_REPORTS_DIR=reports.
Пустой -reports-dir отключает запись. Флаги указываются перед путями.
Коды завершения: 0 — успех, 1 — несовпадение или регрессия, 2 — ошибка ввода, стенда или записи.`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := execute(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func defaultURL() string {
	if v := os.Getenv("TGFAKE_URL"); v != "" {
		return v
	}
	return "http://127.0.0.1:18790"
}

func defaultReportsDir() string {
	if dir, ok := os.LookupEnv("BOTVANE_REPORTS_DIR"); ok {
		return dir
	}
	return "reports"
}

func execute(ctx context.Context, args []string, out, errOut io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(errOut, usage)
		return 2
	}
	cmd := args[0]
	flags := flag.NewFlagSet(cmd, flag.ContinueOnError)
	flags.SetOutput(errOut)
	var strict bool
	var format, base, dir, fixture string
	vars := make(variableFlags)
	switch cmd {
	case "help", "-h", "--help":
		_, err := fmt.Fprintln(out, usage)
		return outputCode(err, errOut, 0)
	case "schema":
		if len(args) != 1 {
			fmt.Fprintln(errOut, usage)
			return 2
		}
		_, err := out.Write(schema.JSON)
		return outputCode(err, errOut, 0)
	case "gui":
		return guiCommand(ctx, args[1:], errOut)
	case "run", "suite", "describe", "validate":
		flags.Var(vars, "var", "value for {{ name }} as name=value (repeatable)")
		if cmd == "run" || cmd == "suite" {
			flags.BoolVar(&strict, "strict-api", false, "fail on unsuccessful Bot API responses")
			flags.StringVar(&fixture, "fixture-url", "", "loopback fixture and coverage adapter URL")
			flags.StringVar(&base, "url", defaultURL(), "tgfake base URL")
			flags.StringVar(&dir, "reports-dir", defaultReportsDir(), "directory for JSON artifacts (empty disables saving)")
		}
	case "report", "compare":
	default:
		fmt.Fprintln(errOut, usage)
		return 2
	}
	flags.StringVar(&format, "format", "text", "output format (text, json)")
	if err := flags.Parse(args[1:]); err != nil {
		return flagExit(err)
	}
	if format != "text" && format != "json" || !validArity(cmd, flags.NArg()) {
		fmt.Fprintln(errOut, usage)
		return 2
	}
	if strict {
		ctx = runner.WithStrictAPI(ctx)
	}
	if fixture != "" {
		var err error
		ctx, err = runner.WithFixture(ctx, fixture)
		if err != nil {
			fmt.Fprintln(errOut, err)
			return 2
		}
	}
	switch cmd {
	case "compare", "report":
		return historical(cmd, flags.Args(), format, out, errOut)
	case "suite":
		return runSuite(ctx, flags.Args(), base, dir, vars, format, out, errOut)
	}
	file := flags.Arg(0)
	scenario, err := readScenario(file, vars)
	if err != nil {
		return diagnostic(file, err, format, out, errOut)
	}
	switch cmd {
	case "validate":
		if format == "json" {
			return outputCode(writeJSON(out, map[string]string{"name": scenario.Name, "status": "valid"}), errOut, 0)
		}
		_, err := fmt.Fprintf(out, "OK  %s\n", scenario.Name)
		return outputCode(err, errOut, 0)
	case "describe":
		if format == "json" {
			return outputCode(writeJSON(out, map[string]any{"name": scenario.Name, "steps": runner.Plan(scenario)}), errOut, 0)
		}
		_, err := fmt.Fprintln(out, runner.Describe(scenario))
		return outputCode(err, errOut, 0)
	}
	result, code := runOne(runner.WithCaseFile(ctx, filepath.Base(file)), scenario, base, dir)
	if format == "json" {
		return outputCode(writeJSON(out, result), errOut, code)
	}
	return outputCode(printRun(out, errOut, result), errOut, code)
}

func validArity(cmd string, n int) bool {
	switch cmd {
	case "compare":
		return n == 2
	case "suite":
		return n > 0
	default:
		return n == 1
	}
}

func flagExit(err error) int {
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	return 2
}

func writeJSON(w io.Writer, value any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(value)
}

func outputCode(err error, errOut io.Writer, code int) int {
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 2
	}
	return code
}

func diagnostic(name string, err error, format string, out, errOut io.Writer) int {
	if format == "json" {
		return outputCode(writeJSON(out, runner.Report{Name: name, Status: "error", Error: err.Error()}), errOut, 2)
	}
	fmt.Fprintln(errOut, err)
	return 2
}

func readScenario(path string, vars map[string]string) (*runner.Scenario, error) {
	data, err := readScenarioData(path)
	if err != nil {
		return nil, err
	}
	scenario, err := runner.ParseWithVars(data, vars)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return scenario, nil
}

func readScenarioData(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(io.LimitReader(file, runner.MaxScenarioBytes+1))
}

type runOutput struct {
	runner.Report
	Artifact      string `json:"artifact,omitempty"`
	ArtifactError string `json:"artifact_error,omitempty"`
}

func runOne(ctx context.Context, sc *runner.Scenario, base, dir string) (runOutput, int) {
	result := runOutput{Report: runner.Run(ctx, base, sc)}
	if dir != "" {
		path, err := reporting.Save(dir, result.Report)
		if err != nil {
			result.ArtifactError = err.Error()
			return result, 2
		}
		result.Artifact = path
	}
	switch result.Status {
	case "passed":
		return result, 0
	case "failed":
		return result, 1
	default:
		return result, 2
	}
}

func printRun(out, errOut io.Writer, r runOutput) error {
	_, err := fmt.Fprintln(out, reporting.Render(r.Report))
	if r.Artifact != "" {
		_, artifactErr := fmt.Fprintf(errOut, "Отчёт: %s\n", r.Artifact)
		err = errors.Join(err, artifactErr)
	}
	if r.ArtifactError != "" {
		_, artifactErr := fmt.Fprintf(errOut, "Ошибка записи отчёта: %s\n", r.ArtifactError)
		err = errors.Join(err, artifactErr)
	}
	return err
}

func historical(cmd string, paths []string, format string, out, errOut io.Writer) int {
	first, err := reporting.Load(paths[0])
	if err != nil {
		return diagnostic(paths[0], err, format, out, errOut)
	}
	if cmd == "report" {
		if format == "json" {
			return outputCode(writeJSON(out, first), errOut, 0)
		}
		_, err = fmt.Fprintln(out, reporting.Render(first))
		return outputCode(err, errOut, 0)
	}
	current, err := reporting.Load(paths[1])
	if err != nil {
		return diagnostic(paths[1], err, format, out, errOut)
	}
	diff, err := reporting.Compare(first, current)
	if err != nil {
		return diagnostic(paths[1], err, format, out, errOut)
	}
	code := 0
	if diff.Regression {
		code = 1
	}
	if format == "json" {
		return outputCode(writeJSON(out, diff), errOut, code)
	}
	_, err = fmt.Fprintln(out, diff.String())
	return outputCode(err, errOut, code)
}
