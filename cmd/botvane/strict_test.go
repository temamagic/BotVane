package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"botvane/internal/reporting"
)

func TestSuiteStrictAPIAndHistory(t *testing.T) {
	var count atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sim/outbox/count":
			fmt.Fprintf(w, `{"count":%d}`, count.Load())
		case "/sim/message":
			count.Add(1)
			fmt.Fprint(w, `{"message_id":1}`)
		case "/sim/outbox":
			fmt.Fprint(w, `{"calls":[{"seq":1,"method":"sendMessage","params":{"chat_id":"55"},"status":200,"response":{"ok":false,"description":"rejected"}}]}`)
		default:
			t.Error(r.URL)
		}
	}))
	defer server.Close()
	dir := t.TempDir()
	file := filepath.Join(dir, "one.yaml")
	if err := os.WriteFile(file, []byte("schema_version: 2\nname: strict\nchat_id: 55\nsteps:\n- {id: act, type: send_message, text: hello}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var out, diagnostics bytes.Buffer
	code := execute(context.Background(), []string{"suite", "-url", server.URL, "-strict-api", "-reports-dir", dir, "-format", "json", file}, &out, &diagnostics)
	var result suiteOutput
	if code != 1 || json.Unmarshal(out.Bytes(), &result) != nil || len(result.Scenarios) != 1 || result.Scenarios[0].APIFailures != 1 || !result.Scenarios[0].StrictAPI {
		t.Fatalf("exit %d output %s stderr %s", code, out.String(), diagnostics.String())
	}
	got, err := reporting.Load(result.Scenarios[0].Artifact)
	if err != nil || !got.StrictAPI || got.APIFailureCount() != 1 || got.Status != "failed" {
		t.Fatalf("history: %v %+v", err, got)
	}
}
