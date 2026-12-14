package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// simClient speaks the HTTP simulation API of tgfake v1.4.0.
type simClient struct {
	baseURL string
	http    *http.Client
}

func newSimClient(baseURL string) (*simClient, error) {
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Hostname() == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") ||
		parsed.User != nil || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return nil, errors.New("tgfake URL must be an HTTP(S) URL without credentials, query, or fragment")
	}
	return &simClient{
		baseURL: strings.TrimRight(parsed.String(), "/"),
		http: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
	}, nil
}

func (s *simClient) request(ctx context.Context, method, path string, input, output any) error {
	var body io.Reader
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return fmt.Errorf("%s %s: %w", method, path, err)
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, s.baseURL+path, body)
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")

	resp, err := s.http.Do(req)
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var failure struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&failure)
		if failure.Error == "" {
			return fmt.Errorf("%s %s: HTTP %s", method, path, resp.Status)
		}
		return fmt.Errorf("%s %s: HTTP %s: %s", method, path, resp.Status, failure.Error)
	}

	decoder := json.NewDecoder(resp.Body)
	if err := decoder.Decode(output); err != nil {
		return fmt.Errorf("%s %s: invalid JSON: %w", method, path, err)
	}
	switch err := decoder.Decode(new(any)); err {
	case io.EOF:
		return nil
	case nil:
		return fmt.Errorf("%s %s: trailing data after JSON response", method, path)
	default:
		return fmt.Errorf("%s %s: reading after JSON response: %w", method, path, err)
	}
}

func (s *simClient) cursor(ctx context.Context) (int64, error) {
	var result struct {
		Count *int64 `json:"count"`
	}
	if err := s.request(ctx, http.MethodGet, "/sim/outbox/count", nil, &result); err != nil {
		return 0, err
	}
	// The v1.4.0 outbox is append-only until a reset; seq starts at 1.
	if result.Count == nil || *result.Count < 0 {
		return 0, errors.New("tgfake outbox count response has no valid count")
	}
	return *result.Count, nil
}

func (s *simClient) calls(ctx context.Context, method string, since int64) ([]Call, error) {
	query := url.Values{"method": {method}, "since": {strconv.FormatInt(since, 10)}}
	var result struct {
		Calls []Call `json:"calls"`
	}
	if err := s.request(ctx, http.MethodGet, "/sim/outbox?"+query.Encode(), nil, &result); err != nil {
		return nil, err
	}
	if result.Calls == nil {
		return nil, errors.New("tgfake outbox response has no calls array")
	}
	return result.Calls, nil
}

func (s *simClient) sendMessage(ctx context.Context, chatID int64, text string) (int64, error) {
	payload := struct {
		ChatID   int64  `json:"chat_id"`
		UserID   int64  `json:"user_id,omitempty"`
		ChatType string `json:"chat_type,omitempty"`
		Text     string `json:"text"`
	}{ChatID: chatID, Text: text}
	if chatID > 0 {
		payload.UserID = chatID
	} else if chatID <= -1000000000000 {
		payload.ChatType = "supergroup"
	} else {
		payload.ChatType = "group"
	}
	var result struct {
		MessageID int64 `json:"message_id"`
	}
	if err := s.request(ctx, http.MethodPost, "/sim/message", payload, &result); err != nil {
		return 0, err
	}
	if result.MessageID <= 0 {
		return 0, errors.New("tgfake message response has no valid message_id")
	}
	return result.MessageID, nil
}

func (s *simClient) tapButton(ctx context.Context, chatID, messageID int64, data string) (string, error) {
	payload := struct {
		ChatID    int64  `json:"chat_id"`
		UserID    int64  `json:"user_id,omitempty"`
		MessageID int64  `json:"message_id"`
		Data      string `json:"data"`
	}{ChatID: chatID, MessageID: messageID, Data: data}
	if chatID > 0 {
		payload.UserID = chatID
	}
	var result struct {
		CallbackQueryID string `json:"callback_query_id"`
	}
	if err := s.request(ctx, http.MethodPost, "/sim/callback", payload, &result); err != nil {
		return "", err
	}
	if result.CallbackQueryID == "" {
		return "", errors.New("tgfake callback response has no callback_query_id")
	}
	return result.CallbackQueryID, nil
}

type inlineButton struct {
	Text         string `json:"text"`
	CallbackData string `json:"callback_data"`
}

type chatMessage struct {
	MessageID int64            `json:"message_id"`
	From      string           `json:"from"`
	Deleted   bool             `json:"deleted"`
	Keyboard  [][]inlineButton `json:"keyboard"`
}

func (s *simClient) chat(ctx context.Context, chatID int64) ([]chatMessage, error) {
	var result struct {
		ChatID   int64         `json:"chat_id"`
		Messages []chatMessage `json:"messages"`
	}
	path := "/sim/chat/" + strconv.FormatInt(chatID, 10)
	if err := s.request(ctx, http.MethodGet, path, nil, &result); err != nil {
		return nil, err
	}
	if result.ChatID != chatID || result.Messages == nil {
		return nil, errors.New("tgfake chat response has no transcript for the selected chat")
	}
	return result.Messages, nil
}
