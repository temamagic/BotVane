package runner

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"
)

func parseEvent(s *Step, f yamlFields, v *scenarioVariables) error {
	fields := map[string]*string{"query": &s.Query, "chat_type": &s.ChatType, "offset": &s.Offset, "result_id": &s.ResultID, "title": &s.Title, "media_type": &s.MediaType, "file_name": &s.FileName, "mime_type": &s.MimeType, "data": &s.Data, "caption": &s.Caption}
	for _, key := range stepFields[s.Type] {
		if key == "duration" || key == "width" || key == "height" {
			n, err := f.integer(key, 0)
			if err != nil || n < 0 || n > 2147483647 {
				return f.fieldError(key, "ожидается неотрицательное целое число до 2147483647")
			}
			switch key {
			case "duration":
				s.Duration = n
			case "width":
				s.Width = n
			case "height":
				s.Height = n
			}
			continue
		}
		node := f.values[key]
		if node == nil && key != "query" && key != "data" && key != "media_type" {
			continue
		}
		if node == nil || node.ShortTag() != "!!str" {
			return f.fieldError(key, "ожидается строка")
		}
		value, err := v.resolve(node, f.path+"."+key, false)
		if err != nil {
			return err
		}
		if strings.TrimSpace(value) == "" && key != "query" && key != "caption" && key != "offset" {
			return f.fieldError(key, "ожидается непустая строка")
		}
		*fields[key] = value
	}
	switch s.Type {
	case "inline_query":
		if s.ChatType == "" {
			s.ChatType = "private"
		}
		switch s.ChatType {
		case "sender", "private", "group", "supergroup", "channel":
		default:
			return f.fieldError("chat_type", "неизвестный тип чата")
		}
	case "choose_inline_result":
		if (s.Title == "") == (s.ResultID == "") {
			return f.fieldError("title", "укажите только одно из title и result_id")
		}
	case "send_media":
		switch s.MediaType {
		case "photo", "document", "video", "audio", "voice", "animation", "video_note":
		default:
			return f.fieldError("media_type", "неизвестный тип медиа")
		}
		if _, err := base64.StdEncoding.Strict().DecodeString(s.Data); err != nil {
			return f.fieldError("data", "ожидается base64")
		}
		if utf8.RuneCountInString(s.Caption) > 1024 {
			return f.fieldError("caption", "допустимо до 1024 символов")
		}
	}
	return nil
}

func selectResult(answer *Call, step Step) (string, error) {
	var results []struct{ ID, Title string }
	if answer == nil || answer.Status != 200 || answer.ResponseUnsent() || json.Unmarshal([]byte(answer.Params["results"]), &results) != nil {
		return "", errors.New("нет успешного ответа answerInlineQuery")
	}
	var id string
	for _, item := range results {
		if step.ResultID != "" && step.ResultID == item.ID || step.Title != "" && step.Title == item.Title {
			if id != "" {
				return "", errors.New("несколько inline-результатов совпали, укажите result_id")
			}
			id = item.ID
		}
	}
	if id == "" {
		return "", errors.New("нет такого результата в ответе бота")
	}
	return id, nil
}

func (r *execution) event(ctx context.Context, s Step, out *StepResult) {
	payload := map[string]any{"chat_id": r.chatID}
	if r.chatID > 0 {
		payload["user_id"] = r.chatID
	} else if r.chatID <= -1000000000000 {
		payload["chat_type"] = "supergroup"
	} else {
		payload["chat_type"] = "group"
	}
	path := "/sim/media"
	switch s.Type {
	case "inline_query":
		path = "/sim/inline"
		delete(payload, "chat_id")
		payload["query"], payload["offset"], payload["chat_type"] = s.Query, s.Offset, s.ChatType
	case "choose_inline_result":
		id, err := selectResult(r.inlineAnswer, s)
		if err != nil {
			setStepError(out, "failed", err)
			return
		}
		path = "/sim/inline/choose"
		delete(payload, "user_id")
		payload["inline_query_id"], payload["result_id"] = r.inlineID, id
	case "send_media":
		payload["width"], payload["height"], payload["duration"] = s.Width, s.Height, s.Duration
		payload["type"], payload["data"], payload["file_name"], payload["mime_type"], payload["caption"] = s.MediaType, s.Data, s.FileName, s.MimeType, s.Caption
	}
	if err := r.openWindow(ctx); err != nil {
		setStepError(out, "error", err)
		return
	}
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	var reply struct {
		Query   string `json:"inline_query_id"`
		Message int64  `json:"message_id"`
		Inline  string `json:"inline_message_id"`
	}
	if err := r.client.request(ctx, http.MethodPost, path, payload, &reply); err != nil {
		setStepError(out, "error", err)
		return
	}
	if s.Type == "inline_query" && reply.Query == "" || s.Type != "inline_query" && reply.Message <= 0 {
		setStepError(out, "error", errors.New("tgfake не вернул идентификатор события"))
		return
	}
	r.inlineID, r.inlineMessage = reply.Query, reply.Inline
	if s.Type == "choose_inline_result" && reply.Inline != "" {
		r.inlineChatMessage = reply.Message
	}
	if r.waitUpdate != nil {
		kind, key := "message", strconv.FormatInt(reply.Message, 10)
		switch s.Type {
		case "inline_query":
			kind, key = "inline_query", reply.Query
		case "choose_inline_result":
			kind, key = "chosen_inline_result", payload["result_id"].(string)
		}
		if err := r.waitUpdate(ctx, kind, key); err != nil {
			setStepError(out, "error", err)
		}
	}
}
