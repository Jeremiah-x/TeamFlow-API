package email

import (
	"context"
	"errors"
)

var (
	// ErrPermanent indicates a non-retryable delivery failure (e.g., invalid email, missing config, 4xx rejection).
	ErrPermanent = errors.New("permanent email delivery error")
	// ErrTemporary indicates a transient delivery failure safe to retry (e.g., 429, 5xx, network timeout).
	ErrTemporary = errors.New("temporary email delivery error")
)

// Provider abstracts transactional email delivery so callers stay independent of the vendor SDK/API.
type Provider interface {
	Send(ctx context.Context, msg Message) (SendResult, error)
}

// SendResult carries provider metadata returned on accepted delivery.
type SendResult struct {
	ProviderMessageID string
}

// IsPermanent reports whether err should not be retried automatically.
func IsPermanent(err error) bool {
	return errors.Is(err, ErrPermanent)
}
