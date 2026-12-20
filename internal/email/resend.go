package email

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

const (
	defaultResendBaseURL = "https://api.resend.com"
	defaultResendTimeout = 10 * time.Second
)

// ResendConfig configures the Resend email provider.
type ResendConfig struct {
	APIKey      string
	DefaultFrom string
	BaseURL     string
	HTTPClient  *http.Client
}

// ResendProvider delivers transactional emails using Resend's REST API.
type ResendProvider struct {
	apiKey      string
	defaultFrom string
	baseURL     string
	httpClient  *http.Client
}

// NewResendProvider creates a Resend-backed Provider.
func NewResendProvider(cfg ResendConfig) *ResendProvider {
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		baseURL = defaultResendBaseURL
	}

	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: defaultResendTimeout}
	}

	return &ResendProvider{
		apiKey:      strings.TrimSpace(cfg.APIKey),
		defaultFrom: strings.TrimSpace(cfg.DefaultFrom),
		baseURL:     baseURL,
		httpClient:  httpClient,
	}
}

type resendEmailRequest struct {
	From    string   `json:"from"`
	To      []string `json:"to"`
	Subject string   `json:"subject"`
	HTML    string   `json:"html,omitempty"`
	Text    string   `json:"text,omitempty"`
}

type resendSuccessResponse struct {
	ID string `json:"id"`
}

type resendErrorResponse struct {
	StatusCode int    `json:"statusCode"`
	Message    string `json:"message"`
	Name       string `json:"name"`
}

// Send dispatches an email via Resend with context timeout and retry/permanent error classification.
func (p *ResendProvider) Send(ctx context.Context, msg Message) (SendResult, error) {
	if p == nil || p.apiKey == "" {
		return SendResult{}, fmt.Errorf("%w: RESEND_API_KEY is not configured", ErrPermanent)
	}

	from := strings.TrimSpace(msg.From)
	if from == "" {
		from = p.defaultFrom
	}
	to := strings.TrimSpace(msg.To)
	subject := strings.TrimSpace(msg.Subject)
	if from == "" || to == "" || subject == "" {
		return SendResult{}, fmt.Errorf("%w: from, to, and subject are required", ErrPermanent)
	}

	reqBody := resendEmailRequest{
		From:    from,
		To:      []string{to},
		Subject: subject,
		HTML:    msg.HTML,
		Text:    msg.Text,
	}
	encoded, err := json.Marshal(reqBody)
	if err != nil {
		return SendResult{}, fmt.Errorf("%w: encode resend request: %v", ErrPermanent, err)
	}

	sendCtx := ctx
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		sendCtx, cancel = context.WithTimeout(ctx, defaultResendTimeout)
		defer cancel()
	}

	req, err := http.NewRequestWithContext(sendCtx, http.MethodPost, p.baseURL+"/emails", bytes.NewReader(encoded))
	if err != nil {
		return SendResult{}, fmt.Errorf("%w: build resend request: %v", ErrPermanent, err)
	}
	req.Header.Set("Authorization", "Bearer "+p.apiKey)
	req.Header.Set("Content-Type", "application/json")
	if key := strings.TrimSpace(msg.IdempotencyKey); key != "" {
		req.Header.Set("Idempotency-Key", key)
	}

	resp, err := p.httpClient.Do(req)
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return SendResult{}, ctx.Err()
		}
		return SendResult{}, fmt.Errorf("%w: resend HTTP request failed: %v", ErrTemporary, err)
	}
	defer func() { _ = resp.Body.Close() }()

	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return SendResult{}, fmt.Errorf("%w: read resend response: %v", ErrTemporary, err)
	}

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		var okResp resendSuccessResponse
		if err := json.Unmarshal(bodyBytes, &okResp); err != nil {
			return SendResult{}, fmt.Errorf("%w: decode resend success payload: %v", ErrTemporary, err)
		}
		return SendResult{ProviderMessageID: okResp.ID}, nil
	}

	errMsg := strings.TrimSpace(string(bodyBytes))
	var apiErr resendErrorResponse
	if json.Unmarshal(bodyBytes, &apiErr) == nil && apiErr.Message != "" {
		errMsg = apiErr.Message
	}

	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return SendResult{}, fmt.Errorf("%w: resend status %d: %s", ErrTemporary, resp.StatusCode, errMsg)
	}

	return SendResult{}, fmt.Errorf("%w: resend status %d: %s", ErrPermanent, resp.StatusCode, errMsg)
}
