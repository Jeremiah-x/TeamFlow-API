package jobs

import (
	"encoding/json"
	"errors"
	"math/rand/v2"
	"time"

	"github.com/hibiken/asynq"
)

const (
	ErrorClassTemporary = "temporary"
	ErrorClassPermanent = "permanent"

	defaultRetryBaseDelay = 15 * time.Second
	defaultRetryMaxDelay  = 30 * time.Minute
)

// IsPermanentError reports whether a job error should skip Asynq retries.
func IsPermanentError(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, asynq.SkipRetry) || errors.Is(err, ErrInvalidPayload)
}

// ClassifyError labels errors as permanent or temporary for structured observability logs.
func ClassifyError(err error) string {
	if IsPermanentError(err) {
		return ErrorClassPermanent
	}
	return ErrorClassTemporary
}

// CalculateExponentialBackoff computes deterministic exponential backoff clamped to maxDelay.
func CalculateExponentialBackoff(attempt int, baseDelay, maxDelay time.Duration) time.Duration {
	if attempt < 0 {
		attempt = 0
	}
	if baseDelay <= 0 {
		baseDelay = defaultRetryBaseDelay
	}
	if maxDelay <= 0 {
		maxDelay = defaultRetryMaxDelay
	}

	shift := min(attempt, 10)
	delay := baseDelay * time.Duration(1<<shift)
	if delay > maxDelay || delay <= 0 {
		return maxDelay
	}
	return delay
}

// ExponentialRetryDelayFunc implements Asynq's RetryDelayFunc with bounded exponential backoff and +/-20% jitter.
func ExponentialRetryDelayFunc(n int, err error, task *asynq.Task) time.Duration {
	delay := CalculateExponentialBackoff(n, defaultRetryBaseDelay, defaultRetryMaxDelay)
	// Add +/-20% jitter to avoid thundering-herd retries when an upstream recovers.
	jitterRange := int64(delay) / 5
	if jitterRange <= 0 {
		return delay
	}
	offset := rand.Int64N(2*jitterRange+1) - jitterRange
	return delay + time.Duration(offset)
}

// SafeLogFields extracts only non-sensitive IDs from JSON job payloads (never tokens, emails, or bodies).
type SafeLogFields struct {
	RecordID       string
	OrganizationID string
}

// ExtractSafeLogFields reads only record and organization identifiers from a raw JSON payload.
func ExtractSafeLogFields(raw []byte) SafeLogFields {
	var fields struct {
		OutboxEventID  string `json:"outbox_event_id"`
		InvitationID   string `json:"invitation_id"`
		ReminderID     string `json:"reminder_id"`
		EntityID       string `json:"entity_id"`
		OrganizationID string `json:"organization_id"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &fields) != nil {
		return SafeLogFields{}
	}

	recordID := firstNonEmpty(
		fields.InvitationID,
		fields.ReminderID,
		fields.EntityID,
		fields.OutboxEventID,
	)

	return SafeLogFields{
		RecordID:       recordID,
		OrganizationID: fields.OrganizationID,
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
