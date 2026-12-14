package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestResetTargetsSelectedChat(t *testing.T) {
	seen := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen++
		var data chatActionRequest
		if err := json.NewDecoder(r.Body).Decode(&data); err != nil || data.ChatID != "8032" ||
			r.Method != http.MethodPost || r.URL.Path != "/fixture/reset" {
			t.Errorf("unexpected reset request %s %s %+v (%v)", r.Method, r.URL.Path, data, err)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer upstream.Close()
	h, err := HandlerWithFixtureReset(t.TempDir(), "", "", upstream.URL+"/fixture/reset")
	if err != nil {
		t.Fatal(err)
	}
	for chatID, expected := range map[string]int{"-8032": http.StatusBadRequest, "8032": http.StatusOK} {
		request := httptest.NewRequest(http.MethodPost, "/api/chat/reset", strings.NewReader(`{"chat_id":"`+chatID+`"}`))
		request.Host = "127.0.0.1:8080"
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Origin", "http://127.0.0.1:8080")
		response := httptest.NewRecorder()
		h.ServeHTTP(response, request)
		assertStatus(t, response, expected)
	}
	if seen != 1 {
		t.Fatalf("reset forwarded %d requests", seen)
	}
}
