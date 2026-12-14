package web

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"

	"botvane/internal/reporting"
	"botvane/internal/runner"

	"go.yaml.in/yaml/v3"
)

//go:embed static
var assets embed.FS

const maxScenarioBytes = runner.MaxScenarioBytes

type editor struct {
	dir          string
	dirInfo      fs.FileInfo
	baseURL      string
	resetURL     string
	reportsDir   string
	historyFiles historyIndex
	saveMu       sync.Mutex
	manualMu     sync.Mutex
	manual       *manualRun
	running      chan struct{}
	run          func(context.Context, string, *runner.Scenario) runner.Report
}

// Handler serves the local YAML editor, executes scenarios, and saves reports in reports/.
func Handler(dir, baseURL string) (http.Handler, error) {
	return HandlerWithReports(dir, baseURL, "reports")
}

// HandlerWithReports serves the YAML editor with a configurable report directory.
// An empty reportsDir disables report persistence and downloads.
func HandlerWithReports(dir, baseURL, reportsDir string) (http.Handler, error) {
	return HandlerWithFixtureReset(dir, baseURL, reportsDir, "")
}

// HandlerWithFixtureReset connects an optional local endpoint for resetting a test chat.
func HandlerWithFixtureReset(dir, baseURL, reportsDir, resetURL string) (http.Handler, error) {
	return newHandlerWithReset(dir, baseURL, reportsDir, resetURL, runner.Run)
}

func newHandlerWithReports(dir, baseURL, reportsDir string, run func(context.Context, string, *runner.Scenario) runner.Report) (http.Handler, error) {
	return newHandlerWithReset(dir, baseURL, reportsDir, "", run)
}

func newHandlerWithReset(dir, baseURL, reportsDir, resetURL string, run func(context.Context, string, *runner.Scenario) runner.Report) (http.Handler, error) {
	if resetURL != "" {
		parsed, err := url.Parse(resetURL)
		if err != nil || parsed.Scheme != "http" || parsed.Host == "" || !loopbackHost(parsed.Host) ||
			parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
			return nil, errors.New("адрес сброса должен быть локальным HTTP-адресом")
		}
	}
	absoluteDir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	dirInfo, err := os.Stat(absoluteDir)
	if err != nil {
		return nil, fmt.Errorf("каталог сценариев: %w", err)
	}
	if !dirInfo.IsDir() {
		return nil, fmt.Errorf("%s: ожидается каталог сценариев", dir)
	}

	e := &editor{dir: absoluteDir, dirInfo: dirInfo, baseURL: baseURL, resetURL: resetURL, reportsDir: reportsDir, running: make(chan struct{}, 1), run: run}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", static("index.html", "text/html; charset=utf-8"))
	mux.HandleFunc("GET /coverage", static("coverage.html", "text/html; charset=utf-8"))
	mux.HandleFunc("GET /api/coverage", func(w http.ResponseWriter, r *http.Request) {
		data, err := runner.Coverage(r.Context(), r.URL.Query().Get("id"))
		if err != nil {
			writeError(w, http.StatusServiceUnavailable, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, data)
	})
	mux.HandleFunc("GET /style.css", static("style.css", "text/css; charset=utf-8"))
	for _, name := range []string{"coverage.js", "editor.js", "history.js", "indent.js", "builder.js", "chat.js", "vendor/yaml.js"} {
		mux.HandleFunc("GET /"+name, static(name, "text/javascript; charset=utf-8"))
	}
	for _, name := range []string{"coverage.css", "builder.css", "chat.css"} {
		mux.HandleFunc("GET /"+name, static(name, "text/css; charset=utf-8"))
	}
	mux.HandleFunc("GET /vendor/yaml.LICENSE", static("vendor/yaml.LICENSE", "text/plain; charset=utf-8"))
	mux.HandleFunc("GET /api/scenarios", e.scenarios)
	mux.HandleFunc("POST /api/scenarios", e.save)
	mux.HandleFunc("PUT /api/scenarios", e.save)
	mux.HandleFunc("POST /api/validate", e.execute)
	mux.HandleFunc("POST /api/describe", e.execute)
	mux.HandleFunc("POST /api/run", e.execute)
	mux.HandleFunc("POST /api/suite", e.suite)
	mux.HandleFunc("POST /api/step-run", e.startManualRun)
	mux.HandleFunc("POST /api/step-run/{id}/{index}", e.nextManualStep)
	mux.HandleFunc("POST /api/step-run/{id}/stop", e.stopManualRun)
	mux.HandleFunc("GET /api/history", e.history)
	mux.HandleFunc("GET /api/history/run", e.history)
	mux.HandleFunc("GET /api/history/compare", e.history)
	mux.HandleFunc("GET /api/reports/{name}", e.downloadReport)
	mux.HandleFunc("GET /api/chat", e.chat)
	mux.HandleFunc("GET /api/chat/reset", e.resetCapability)
	mux.HandleFunc("POST /api/chat/reset", e.resetChat)
	mux.HandleFunc("POST /api/chat/message", e.chatAction)
	mux.HandleFunc("POST /api/chat/callback", e.chatAction)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if !loopbackHost(r.Host) {
			writeError(w, http.StatusForbidden, "Редактор доступен по локальному адресу.")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !sameOrigin(r) {
			writeError(w, http.StatusForbidden, "Запрос отправлен с другого сайта.")
			return
		}
		mux.ServeHTTP(w, r)
	}), nil
}

func static(name, contentType string) http.HandlerFunc {
	content, err := assets.ReadFile("static/" + name)
	if err != nil {
		panic(err)
	}
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", contentType)
		_, _ = w.Write(content)
	}
}

func loopbackHost(authority string) bool {
	host, _, err := net.SplitHostPort(authority)
	if err != nil {
		host = authority
	}
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	addr, err := netip.ParseAddr(host)
	return err == nil && addr.Unmap().IsLoopback()
}

func sameOrigin(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "", "none", "same-origin":
	default:
		return false
	}
	origin := r.Header.Get("Origin")
	scheme := "http://"
	if r.TLS != nil {
		scheme = "https://"
	}
	return origin == "" || strings.EqualFold(origin, scheme+r.Host)
}

func validName(name string) bool {
	if !filepath.IsLocal(name) || strings.ContainsAny(name, "/\\:") || strings.ContainsFunc(name, unicode.IsControl) {
		return false
	}
	ext := strings.ToLower(filepath.Ext(name))
	return (ext == ".yaml" || ext == ".yml") && len(name) > len(ext)
}

func (e *editor) openDir() (*os.Root, error) {
	dir, err := os.OpenRoot(e.dir)
	if err != nil {
		return nil, err
	}
	info, err := dir.Stat(".")
	if err != nil || !os.SameFile(info, e.dirInfo) {
		_ = dir.Close()
		return nil, errors.New("каталог сценариев изменился")
	}
	return dir, nil
}

type document struct {
	Content  *string `json:"content"`
	Revision string  `json:"revision,omitempty"`
}

type scenarioMetadata struct {
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
}

func readScenarioMetadata(data []byte) scenarioMetadata {
	var doc yaml.Node
	if yaml.Unmarshal(data, &doc) != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return scenarioMetadata{}
	}
	var metadata scenarioMetadata
	fields := doc.Content[0].Content
	for i := 0; i < len(fields); i += 2 {
		value := fields[i+1]
		if value.Kind != yaml.ScalarNode || value.ShortTag() != "!!str" {
			continue
		}
		switch fields[i].Value {
		case "name":
			metadata.Name = strings.TrimSpace(value.Value)
		case "description":
			metadata.Description = strings.TrimSpace(value.Value)
		}
	}
	return metadata
}

func (e *editor) scenarios(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	if r.URL.Query().Has("name") && !validName(name) {
		writeError(w, http.StatusBadRequest, "Укажите имя файла с расширением .yaml или .yml.")
		return
	}

	dir, err := e.openDir()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Не удалось открыть каталог сценариев.")
		return
	}
	defer dir.Close()

	if name == "" {
		files, err := scenarioFiles(dir)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Не удалось прочитать список сценариев.")
			return
		}
		metadata := make(map[string]scenarioMetadata)
		for _, file := range files {
			if data, err := readScenario(dir, file); err == nil {
				metadata[file] = readScenarioMetadata(data)
			}
		}
		writeJSON(w, http.StatusOK, struct {
			Files    []string                    `json:"files"`
			Metadata map[string]scenarioMetadata `json:"metadata"`
		}{Files: files, Metadata: metadata})
		return
	}

	data, err := readScenario(dir, name)
	switch {
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, errNotRegular):
		writeError(w, http.StatusNotFound, "Файл сценария не найден.")
	case errors.Is(err, errTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "Размер сценария превышает 1 МиБ.")
	case err != nil:
		writeError(w, http.StatusInternalServerError, "Не удалось прочитать сценарий.")
	default:
		content := string(data)
		revision := contentRevision(data)
		w.Header().Set("ETag", revision)
		writeJSON(w, http.StatusOK, document{Content: &content, Revision: revision})
	}
}

var (
	errNotRegular = errors.New("not a regular file")
	errTooLarge   = errors.New("scenario exceeds size limit")
)

func scenarioFiles(dir *os.Root) ([]string, error) {
	entries, err := fs.ReadDir(dir.FS(), ".")
	if err != nil {
		return nil, err
	}
	files := []string{}
	for _, entry := range entries {
		if entry.Type().IsRegular() && validName(entry.Name()) {
			files = append(files, entry.Name())
		}
	}
	return files, nil
}

func readScenario(dir *os.Root, name string) ([]byte, error) {
	f, _, err := openRegularFile(dir, name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxScenarioBytes+1))
	if len(data) > maxScenarioBytes {
		return nil, errTooLarge
	}
	return data, err
}

func openRegularFile(dir *os.Root, name string) (*os.File, fs.FileInfo, error) {
	info, err := dir.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, errNotRegular
	}
	f, err := dir.Open(name)
	if err != nil {
		return nil, nil, err
	}
	opened, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	if !os.SameFile(info, opened) {
		_ = f.Close()
		return nil, nil, errNotRegular
	}
	return f, opened, nil
}

func matchesRevision(header string, data []byte) bool {
	revision := contentRevision(data)
	return header == "*" || slices.ContainsFunc(strings.Split(header, ","), func(tag string) bool { return strings.TrimSpace(tag) == revision })
}

func contentRevision(data []byte) string {
	return fmt.Sprintf(`"%x"`, sha256.Sum256(data))
}

func (e *editor) save(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	if !validName(name) {
		writeError(w, http.StatusBadRequest, "Укажите имя файла с расширением .yaml или .yml.")
		return
	}
	content, ok := readDocument(w, r)
	if !ok {
		return
	}
	dir, err := e.openDir()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Не удалось открыть каталог сценариев.")
		return
	}
	defer dir.Close()

	create := r.Method == http.MethodPost
	// Serialize the revision check and publication across tabs served by this editor.
	e.saveMu.Lock()
	defer e.saveMu.Unlock()
	if expected := r.Header.Get("If-Match"); !create && expected != "" {
		data, err := readScenario(dir, name)
		switch {
		case errors.Is(err, fs.ErrNotExist), errors.Is(err, errNotRegular), errors.Is(err, errTooLarge):
			writeError(w, http.StatusPreconditionFailed, "Файл удалён или заменён. Ваш черновик остался в редакторе.")
			return
		case err != nil:
			writeError(w, http.StatusInternalServerError, "Не удалось проверить сохранённую версию файла.")
			return
		case !matchesRevision(expected, data):
			writeError(w, http.StatusPreconditionFailed, "Файл изменился после открытия. Ваш черновик остался в редакторе. Скопируйте нужные правки перед повторным открытием.")
			return
		}
	}
	err = saveScenario(dir, name, content, create)
	switch {
	case errors.Is(err, fs.ErrExist):
		writeError(w, http.StatusConflict, "Файл с таким именем уже существует.")
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, errNotRegular):
		writeError(w, http.StatusNotFound, "Файл сценария не найден.")
	case err != nil:
		writeError(w, http.StatusInternalServerError, "Не удалось сохранить сценарий.")
	case create:
		w.Header().Set("ETag", contentRevision([]byte(content)))
		w.WriteHeader(http.StatusCreated)
	default:
		w.Header().Set("ETag", contentRevision([]byte(content)))
		w.WriteHeader(http.StatusNoContent)
	}
}

func saveScenario(dir *os.Root, name, content string, create bool) error {
	mode := fs.FileMode(0o644)
	if !create {
		info, err := dir.Lstat(name)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return errNotRegular
		}
		mode = info.Mode().Perm()
	}
	tmpName := ".botvane-" + rand.Text()
	tmp, err := dir.OpenFile(tmpName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	defer dir.Remove(tmpName)
	_, writeErr := io.WriteString(tmp, content)
	closeErr := tmp.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return err
	}
	if create {
		// Publish a complete file without replacing an existing scenario.
		return dir.Link(tmpName, name)
	}
	return dir.Rename(tmpName, name)
}

func (e *editor) execute(w http.ResponseWriter, r *http.Request) {
	content, ok := readDocument(w, r)
	if !ok {
		return
	}
	scenario, err := runner.Parse([]byte(content))
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	switch r.URL.Path {
	case "/api/validate":
		w.WriteHeader(http.StatusNoContent)
		return
	case "/api/describe":
		writeJSON(w, http.StatusOK, map[string]string{"narrative": runner.Describe(scenario)})
		return
	}
	select {
	case e.running <- struct{}{}:
		defer func() { <-e.running }()
	default:
		writeError(w, http.StatusConflict, "Другой сценарий уже выполняется.")
		return
	}
	report := e.run(r.Context(), e.baseURL, scenario)
	writeJSON(w, http.StatusOK, e.runResult(report, true))
}

func (e *editor) runResult(report runner.Report, save bool) runResponse {
	response := runResponse{Report: report, Narrative: reporting.Render(report), StepEvidence: runStepEvidence(report.Steps)}
	if save {
		response.ArtifactPath, response.ArtifactURL, response.ArtifactError = e.saveReport(report)
	}
	return response
}

func (e *editor) saveReport(report runner.Report) (path, download, warning string) {
	if e.reportsDir == "" {
		return "", "", ""
	}
	path, err := reporting.Save(e.reportsDir, report)
	if err != nil {
		return "", "", fmt.Sprintf("Не удалось сохранить отчёт: %v", err)
	}
	return path, "/api/reports/" + url.PathEscape(filepath.Base(path)), ""
}

type runResponse struct {
	runner.Report
	Narrative     string         `json:"narrative"`
	StepEvidence  []stepEvidence `json:"step_evidence"`
	ArtifactPath  string         `json:"artifact_path,omitempty"`
	ArtifactURL   string         `json:"artifact_url,omitempty"`
	ArtifactError string         `json:"artifact_error,omitempty"`
}

var reportName = regexp.MustCompile(`^\d{8}T\d{6}\.\d{9}Z[-_][^/\\:\p{Cc}]+\.json$`)

func (e *editor) downloadReport(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if e.reportsDir == "" || !reportName.MatchString(name) || !filepath.IsLocal(name) {
		writeError(w, http.StatusNotFound, "Отчёт не найден.")
		return
	}
	dir, err := os.OpenRoot(e.reportsDir)
	if err != nil {
		writeError(w, http.StatusNotFound, "Отчёт не найден.")
		return
	}
	defer dir.Close()
	file, info, err := openRegularFile(dir, name)
	if err != nil {
		writeError(w, http.StatusNotFound, "Отчёт не найден.")
		return
	}
	defer file.Close()
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	http.ServeContent(w, r, name, info.ModTime(), file)
}

func readDocument(w http.ResponseWriter, r *http.Request) (string, bool) {
	contentType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if contentType != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "Ожидается запрос в формате JSON.")
		return "", false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 6*maxScenarioBytes+1024)
	decoder := json.NewDecoder(r.Body)
	var doc document
	err := decoder.Decode(&doc)
	if err == nil {
		err = decoder.Decode(new(any))
		if err == io.EOF && doc.Content != nil {
			if len(*doc.Content) <= maxScenarioBytes {
				return *doc.Content, true
			}
			err = errTooLarge
		}
	}
	var limitError *http.MaxBytesError
	if errors.As(err, &limitError) || errors.Is(err, errTooLarge) {
		writeError(w, http.StatusRequestEntityTooLarge, "Размер сценария превышает 1 МиБ.")
	} else {
		writeError(w, http.StatusBadRequest, "Ожидается JSON со строковым полем content.")
	}
	return "", false
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
