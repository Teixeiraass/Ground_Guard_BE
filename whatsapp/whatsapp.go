// Package whatsapp sends alerts and verification codes over WhatsApp.
//
// Messages a business starts must use templates approved by Meta, so both
// kinds of message are templates: an alert template (title and text) and an
// authentication template (the code).
package whatsapp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Sender delivers WhatsApp messages. Phones are E.164 (+5511999998888).
type Sender interface {
	// Enabled is false when no provider is configured: the app hides the
	// channel and nothing is sent.
	Enabled() bool
	SendAlert(ctx context.Context, phone, title, body string) error
	SendCode(ctx context.Context, phone, code string) error
}

// ErrDisabled is returned by the no-op sender.
var ErrDisabled = errors.New("whatsapp is not configured")

type noop struct{}

// NewNoop is the sender used while no provider is configured.
func NewNoop() Sender { return noop{} }

func (noop) Enabled() bool                                           { return false }
func (noop) SendAlert(context.Context, string, string, string) error { return ErrDisabled }
func (noop) SendCode(context.Context, string, string) error          { return ErrDisabled }

// Config of the Meta WhatsApp Cloud API.
type Config struct {
	Token         string
	PhoneNumberID string
	AlertTemplate string
	CodeTemplate  string
	// BaseURL is only set by tests.
	BaseURL string
}

// New returns the Cloud API sender, or the no-op one when the token or the
// phone number id is missing.
func New(cfg Config) Sender {
	if cfg.Token == "" || cfg.PhoneNumberID == "" {
		return NewNoop()
	}
	if cfg.AlertTemplate == "" {
		cfg.AlertTemplate = "ground_guard_alerta"
	}
	if cfg.CodeTemplate == "" {
		cfg.CodeTemplate = "ground_guard_codigo"
	}
	if cfg.BaseURL == "" {
		cfg.BaseURL = "https://graph.facebook.com/v21.0"
	}
	return &cloudAPI{cfg: cfg, http: &http.Client{Timeout: 10 * time.Second}}
}

type cloudAPI struct {
	cfg  Config
	http *http.Client
}

func (c *cloudAPI) Enabled() bool { return true }

type textParam struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type component struct {
	Type       string      `json:"type"`
	SubType    string      `json:"sub_type,omitempty"`
	Index      string      `json:"index,omitempty"`
	Parameters []textParam `json:"parameters"`
}

type templateMessage struct {
	MessagingProduct string `json:"messaging_product"`
	To               string `json:"to"`
	Type             string `json:"type"`
	Template         struct {
		Name     string `json:"name"`
		Language struct {
			Code string `json:"code"`
		} `json:"language"`
		Components []component `json:"components"`
	} `json:"template"`
}

// maxParamLen keeps parameters under the template limits; the alert is a
// heads-up, the full text is in the app.
const maxParamLen = 900

func clip(s string) string {
	// WhatsApp rejects new lines and long runs of spaces in parameters.
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > maxParamLen {
		return string(r[:maxParamLen-1]) + "…"
	}
	return s
}

func (c *cloudAPI) SendAlert(ctx context.Context, phone, title, body string) error {
	msg := newTemplate(phone, c.cfg.AlertTemplate)
	msg.Template.Components = []component{{
		Type:       "body",
		Parameters: []textParam{{Type: "text", Text: clip(title)}, {Type: "text", Text: clip(body)}},
	}}
	return c.send(ctx, msg)
}

func (c *cloudAPI) SendCode(ctx context.Context, phone, code string) error {
	msg := newTemplate(phone, c.cfg.CodeTemplate)
	// Authentication templates take the code in the body and in the
	// copy-code button.
	msg.Template.Components = []component{
		{Type: "body", Parameters: []textParam{{Type: "text", Text: code}}},
		{Type: "button", SubType: "url", Index: "0", Parameters: []textParam{{Type: "text", Text: code}}},
	}
	return c.send(ctx, msg)
}

func newTemplate(phone, name string) templateMessage {
	var msg templateMessage
	msg.MessagingProduct = "whatsapp"
	msg.To = strings.TrimPrefix(phone, "+")
	msg.Type = "template"
	msg.Template.Name = name
	msg.Template.Language.Code = "pt_BR"
	return msg
}

func (c *cloudAPI) send(ctx context.Context, msg templateMessage) error {
	payload, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	url := fmt.Sprintf("%s/%s/messages", c.cfg.BaseURL, c.cfg.PhoneNumberID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.cfg.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		// The body explains the refusal (template not approved, number not
		// on WhatsApp...) and carries no secret.
		detail, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("whatsapp: status %d: %s", resp.StatusCode, strings.TrimSpace(string(detail)))
	}
	return nil
}
