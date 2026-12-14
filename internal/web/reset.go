package web

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strconv"
)

func (e *editor) resetCapability(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"enabled": e.resetURL != ""})
}

func (e *editor) resetChat(w http.ResponseWriter, r *http.Request) {
	if e.resetURL == "" {
		writeError(w, http.StatusNotFound, "Сброс тестовых данных не настроен.")
		return
	}
	input, ok := readChatAction(w, r)
	if !ok {
		return
	}
	chatID, err := strconv.ParseInt(input.ChatID, 10, 64)
	if err != nil || chatID <= 0 {
		writeError(w, http.StatusBadRequest, "Сброс доступен только для личного чата.")
		return
	}
	select {
	case e.running <- struct{}{}:
		defer func() { <-e.running }()
	default:
		writeError(w, http.StatusConflict, "Дождитесь завершения сценария или действия в чате.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), chatTimeout)
	defer cancel()
	body, _ := json.Marshal(struct {
		ChatID string `json:"chat_id"`
	}{ChatID: strconv.FormatInt(chatID, 10)})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.resetURL, bytes.NewReader(body))
	if err != nil {
		writeError(w, http.StatusBadGateway, "Не удалось подготовить сброс тестовых данных.")
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-BotVane-Fixture", "reset")
	response, err := chatHTTP.Do(req)
	if err != nil {
		writeError(w, http.StatusBadGateway, "Стенд сброса тестовых данных недоступен.")
		return
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		writeError(w, http.StatusBadGateway, "Стенд не смог сбросить тестовые данные.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"chat_id": input.ChatID})
}
