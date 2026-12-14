// Package runner executes versioned BotVane scenarios through the tgfake HTTP simulation API.
package runner

import (
	"encoding/json"
	"time"
)

type Scenario struct {
	SchemaVersion  int               `yaml:"schema_version"`
	Name           string            `yaml:"name"`
	Description    string            `yaml:"description,omitempty"`
	ChatID         int64             `yaml:"chat_id"`
	TimeoutSeconds int               `yaml:"timeout_seconds"`
	Variables      map[string]string `yaml:"variables,omitempty"`
	Fixtures       map[string]any    `yaml:"fixtures,omitempty"`
	Steps          []Step            `yaml:"steps"`
}

type MessageEntity struct {
	Type          string `json:"type" yaml:"type"`
	Offset        int64  `json:"offset" yaml:"offset"`
	Length        int64  `json:"length" yaml:"length"`
	CustomEmojiID string `json:"custom_emoji_id,omitempty" yaml:"custom_emoji_id,omitempty"`
	URL           string `json:"url,omitempty" yaml:"url,omitempty"`
}

type Step struct {
	Entities     []MessageEntity   `yaml:"entities,omitempty"`
	MemberStatus string            `yaml:"status,omitempty"`
	CallbackData string            `yaml:"callback_data,omitempty"`
	ID           string            `yaml:"id"`
	Type         string            `yaml:"type"`
	Description  string            `yaml:"description,omitempty"`
	Text         string            `yaml:"text"`
	Query        string            `yaml:"query,omitempty"`
	ChatType     string            `yaml:"chat_type,omitempty"`
	Offset       string            `yaml:"offset,omitempty"`
	ResultID     string            `yaml:"result_id,omitempty"`
	Title        string            `yaml:"title,omitempty"`
	Duration     int64             `yaml:"duration,omitempty"`
	Width        int64             `yaml:"width,omitempty"`
	Height       int64             `yaml:"height,omitempty"`
	MediaType    string            `yaml:"media_type,omitempty"`
	Data         string            `yaml:"data,omitempty"`
	FileName     string            `yaml:"file_name,omitempty"`
	Caption      string            `yaml:"caption,omitempty"`
	MimeType     string            `yaml:"mime_type,omitempty"`
	Event        string            `yaml:"event,omitempty"`
	Method       string            `yaml:"method"`
	Params       map[string]string `yaml:"params"`
	SaveAs       string            `yaml:"save_as"`
	MessageRef   string            `yaml:"message_ref"`
	Selector     Selector          `yaml:"selector"`
	Assertion    Assertion         `yaml:"assertion"`
}

type Selector struct {
	Text                 string `yaml:"text"`
	TextContains         string `yaml:"text_contains"`
	CallbackData         string `yaml:"callback_data"`
	CallbackDataContains string `yaml:"callback_data_contains"`
}

type Assertion struct {
	Kind     string `yaml:"kind"`
	CallRef  string `yaml:"call_ref"`
	Expected any    `yaml:"expected"`
	Soft     bool   `yaml:"soft"`
}

type Call struct {
	Seq          int64             `json:"seq"`
	At           string            `json:"at,omitempty"`
	Method       string            `json:"method"`
	Params       map[string]string `json:"params"`
	Status       int               `json:"status"`
	Response     json.RawMessage   `json:"response"`
	ResponseSent *bool             `json:"response_sent,omitempty"`
}

// ResponseUnsent reports whether tgfake recorded that no response was sent.
func (c *Call) ResponseUnsent() bool {
	return c != nil && c.ResponseSent != nil && !*c.ResponseSent
}

func (c *Call) responseAvailable() bool {
	return c != nil && len(c.Response) > 0 && !c.ResponseUnsent()
}

const ReportVersion = 1

type Report struct {
	StrictAPI  bool          `json:"strict_api,omitempty"`
	Version    int           `json:"report_version,omitempty"`
	Name       string        `json:"name"`
	Status     string        `json:"status"`
	StartedAt  time.Time     `json:"started_at,omitzero"`
	FinishedAt time.Time     `json:"finished_at,omitzero"`
	Plan       []PlannedStep `json:"plan,omitempty"`
	Steps      []StepResult  `json:"steps"`
	Error      string        `json:"error,omitempty"`
}

type PlannedStep struct {
	ID          string `json:"id"`
	Type        string `json:"type"`
	Action      string `json:"action"`
	Description string `json:"description,omitempty"`
}

type StepResult struct {
	APIFailures        []Call `json:"api_failures,omitempty"`
	ID                 string `json:"id"`
	Type               string `json:"type"`
	Action             string `json:"action,omitempty"`
	Description        string `json:"description,omitempty"`
	Status             string `json:"status"`
	Error              string `json:"error,omitempty"`
	Call               *Call  `json:"call,omitempty"`
	Expected           any    `json:"expected,omitempty"`
	Actual             any    `json:"actual,omitempty"`
	ObservationMissing bool   `json:"observation_missing,omitempty"`
}
