package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	chatTimeout     = 5 * time.Second
	maxChatInput    = 1 << 20
	maxChatResponse = 32 << 20
)

var chatHTTP = http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

type chatTranscript struct {
	ChatID   int64 `json:"chat_id"`
	Messages []struct {
		MessageID int64  `json:"message_id"`
		From      string `json:"from"`
		Deleted   bool   `json:"deleted"`
		Keyboard  [][]struct {
			CallbackData string `json:"callback_data"`
		} `json:"keyboard"`
	} `json:"messages"`
}

func (c chatTranscript) hasButton(messageID int64, data string) bool {
	for _, message := range c.Messages {
		if message.MessageID != messageID || message.From != "bot" || message.Deleted {
			continue
		}
		for _, row := range message.Keyboard {
			for _, button := range row {
				if button.CallbackData == data {
					return true
				}
			}
		}
	}
	return false
}

func (e *editor) chat(w http.ResponseWriter, r *http.Request) {
	chatID, err := strconv.ParseInt(r.URL.Query().Get("chat_id"), 10, 64)
	if err != nil || chatID == 0 {
		writeError(w, http.StatusBadRequest, "Укажите ненулевой числовой ID чата.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), chatTimeout)
	defer cancel()
	_, raw := e.readChat(w, ctx, chatID)
	if raw != nil {
		writeChatJSON(w, raw)
	}
}

type chatActionRequest struct {
	ChatID    string `json:"chat_id"`
	Text      string `json:"text"`
	MessageID int64  `json:"message_id"`
	Data      string `json:"data"`
}

type chatInjection struct {
	ChatID    int64  `json:"chat_id"`
	UserID    int64  `json:"user_id,omitempty"`
	ChatType  string `json:"chat_type,omitempty"`
	Text      string `json:"text,omitempty"`
	MessageID int64  `json:"message_id,omitempty"`
	Data      string `json:"data,omitempty"`
}

func (e *editor) chatAction(w http.ResponseWriter, r *http.Request) {
	input, ok := readChatAction(w, r)
	if !ok {
		return
	}
	chatID, err := strconv.ParseInt(input.ChatID, 10, 64)
	if err != nil || chatID == 0 {
		writeError(w, http.StatusBadRequest, "Укажите ненулевой числовой ID чата.")
		return
	}
	callback := r.URL.Path == "/api/chat/callback"
	if callback && (input.MessageID <= 0 || input.Data == "") {
		writeError(w, http.StatusBadRequest, "Укажите ID сообщения и данные кнопки.")
		return
	}
	if !callback && strings.TrimSpace(input.Text) == "" {
		writeError(w, http.StatusBadRequest, "Введите текст сообщения.")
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
	payload := chatInjection{ChatID: chatID}
	if chatID > 0 {
		payload.UserID = chatID
	}
	path := "/sim/message"
	if callback {
		transcript, raw := e.readChat(w, ctx, chatID)
		if raw == nil {
			return
		}
		if !transcript.hasButton(input.MessageID, input.Data) {
			writeError(w, http.StatusConflict, "Эта кнопка больше недоступна в чате.")
			return
		}
		path = "/sim/callback"
		payload.MessageID = input.MessageID
		payload.Data = input.Data
	} else {
		payload.Text = input.Text
		if chatID <= -1000000000000 {
			payload.ChatType = "supergroup"
		} else if chatID < 0 {
			payload.ChatType = "group"
		}
	}
	raw := e.chatRequest(w, ctx, http.MethodPost, path, &payload)
	if raw == nil {
		return
	}
	var ack struct {
		MessageID       int64  `json:"message_id"`
		CallbackQueryID string `json:"callback_query_id"`
	}
	if err := json.Unmarshal(raw, &ack); err != nil || (callback && ack.CallbackQueryID == "") || (!callback && ack.MessageID <= 0) {
		writeError(w, http.StatusBadGateway, "tgfake не подтвердил действие в чате.")
		return
	}
	writeChatJSON(w, raw)
}

func readChatAction(w http.ResponseWriter, r *http.Request) (chatActionRequest, bool) {
	var input chatActionRequest
	contentType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if contentType != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "Ожидается запрос в формате JSON.")
		return input, false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxChatInput))
	decoder.DisallowUnknownFields()
	err := decoder.Decode(&input)
	if err == nil {
		err = decoder.Decode(new(any))
		if err == io.EOF {
			return input, true
		}
	}
	var limitError *http.MaxBytesError
	if errors.As(err, &limitError) {
		writeError(w, http.StatusRequestEntityTooLarge, "Размер запроса превышает 1 МиБ.")
	} else {
		writeError(w, http.StatusBadRequest, "Некорректный запрос чата.")
	}
	return input, false
}

func (e *editor) readChat(w http.ResponseWriter, ctx context.Context, chatID int64) (chatTranscript, []byte) {
	var transcript chatTranscript
	path := "/sim/chat/" + strconv.FormatInt(chatID, 10)
	raw := e.chatRequest(w, ctx, http.MethodGet, path, nil)
	if raw == nil {
		return transcript, nil
	}
	if err := json.Unmarshal(raw, &transcript); err != nil || transcript.ChatID != chatID || transcript.Messages == nil {
		writeError(w, http.StatusBadGateway, "tgfake вернул некорректную историю чата.")
		return transcript, nil
	}
	return transcript, raw
}

func (e *editor) chatRequest(w http.ResponseWriter, ctx context.Context, method, path string, input *chatInjection) []byte {
	base, err := url.Parse(e.baseURL)
	if err != nil || base.Hostname() == "" || (base.Scheme != "http" && base.Scheme != "https") ||
		base.User != nil || base.RawQuery != "" || base.ForceQuery || base.Fragment != "" {
		writeError(w, http.StatusBadGateway, "Не настроен HTTP-адрес tgfake.")
		return nil
	}
	var body io.Reader
	if input != nil {
		// The payload contains only integers and strings.
		raw, _ := json.Marshal(input)
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(base.String(), "/")+path, body)
	if err != nil {
		writeChatTransportError(w, err)
		return nil
	}
	req.Header.Set("Accept", "application/json")
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := chatHTTP.Do(req)
	if err != nil {
		writeChatTransportError(w, err)
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var failure struct {
			Error string `json:"error"`
		}
		if resp.StatusCode >= 400 && resp.StatusCode < 500 &&
			json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&failure) == nil && failure.Error != "" {
			writeError(w, resp.StatusCode, failure.Error)
		} else {
			writeError(w, http.StatusBadGateway, "tgfake не смог выполнить запрос.")
		}
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxChatResponse+1))
	if err != nil {
		writeChatTransportError(w, err)
		return nil
	}
	if len(raw) > maxChatResponse {
		writeError(w, http.StatusBadGateway, "Ответ tgfake превышает 32 МиБ.")
		return nil
	}
	if !bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) || !json.Valid(raw) {
		writeError(w, http.StatusBadGateway, "tgfake вернул некорректный JSON.")
		return nil
	}
	return raw
}

func writeChatTransportError(w http.ResponseWriter, err error) {
	if errors.Is(err, context.DeadlineExceeded) {
		writeError(w, http.StatusGatewayTimeout, "tgfake не ответил вовремя.")
	} else {
		writeError(w, http.StatusBadGateway, "Не удалось связаться с tgfake.")
	}
}

func writeChatJSON(w http.ResponseWriter, raw []byte) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write(raw)
}
