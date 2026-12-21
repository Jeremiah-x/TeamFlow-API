package email_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jeremiah-x2/teamflow-api/internal/email"
)

func TestRenderInvitationEmail(t *testing.T) {
	expiresAt := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	htmlBody, textBody, err := email.RenderInvitationEmail("Acme <Core>", "admin", "http://localhost:3000/invitations/tok123", expiresAt)
	if err != nil {
		t.Fatalf("RenderInvitationEmail failed: %v", err)
	}
	if !strings.Contains(htmlBody, "Acme &lt;Core&gt;") {
		t.Fatalf("expected HTML-escaped organization name in body, got %s", htmlBody)
	}
	if !strings.Contains(htmlBody, "http://localhost:3000/invitations/tok123") {
		t.Fatalf("expected invitation URL in HTML body")
	}
	if !strings.Contains(textBody, "admin") || !strings.Contains(textBody, "2026-12-28 12:00 UTC") {
		t.Fatalf("unexpected text body: %s", textBody)
	}
}

func TestRenderPasswordResetEmail(t *testing.T) {
	expiresAt := time.Date(2026, 12, 28, 12, 30, 0, 0, time.UTC)
	htmlBody, textBody, err := email.RenderPasswordResetEmail("Alice <Admin>", "http://localhost:3000/reset-password?token=tok123", expiresAt)
	if err != nil {
		t.Fatalf("RenderPasswordResetEmail failed: %v", err)
	}
	if !strings.Contains(htmlBody, "Alice &lt;Admin&gt;") {
		t.Fatalf("expected HTML-escaped name, got %s", htmlBody)
	}
	if !strings.Contains(htmlBody, "http://localhost:3000/reset-password?token=tok123") {
		t.Fatalf("expected reset URL in HTML body")
	}
	if !strings.Contains(textBody, "2026-12-28 12:30 UTC") {
		t.Fatalf("expected expiry timestamp in text body: %s", textBody)
	}
}

func TestResendProvider_Send(t *testing.T) {
	t.Run("successful delivery sends auth, idempotency key, and parses message ID", func(t *testing.T) {
		var gotAuth, gotIdemKey string
		var gotPayload map[string]any

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotAuth = r.Header.Get("Authorization")
			gotIdemKey = r.Header.Get("Idempotency-Key")
			_ = json.NewDecoder(r.Body).Decode(&gotPayload)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"re_msg_123"}`))
		}))
		defer srv.Close()

		p := email.NewResendProvider(email.ResendConfig{
			APIKey:      "re_secret_test",
			DefaultFrom: "onboarding@resend.dev",
			BaseURL:     srv.URL,
		})

		res, err := p.Send(context.Background(), email.Message{
			To:             "invitee@example.com",
			Subject:        "Join Acme",
			HTML:           "<p>Hello</p>",
			Text:           "Hello",
			IdempotencyKey: "invitation:inv-1",
		})
		if err != nil {
			t.Fatalf("Send failed: %v", err)
		}
		if res.ProviderMessageID != "re_msg_123" {
			t.Fatalf("expected re_msg_123, got %q", res.ProviderMessageID)
		}
		if gotAuth != "Bearer re_secret_test" || gotIdemKey != "invitation:inv-1" {
			t.Fatalf("unexpected headers: auth=%q idem=%q", gotAuth, gotIdemKey)
		}
		if gotPayload["from"] != "onboarding@resend.dev" || gotPayload["subject"] != "Join Acme" {
			t.Fatalf("unexpected payload: %+v", gotPayload)
		}
	})

	t.Run("classifies 429 and 5xx as temporary and 422/missing key as permanent", func(t *testing.T) {
		unconfigured := email.NewResendProvider(email.ResendConfig{DefaultFrom: "onboarding@resend.dev"})
		if _, err := unconfigured.Send(context.Background(), email.Message{To: "a@b.com", Subject: "Hi"}); !errors.Is(err, email.ErrPermanent) {
			t.Fatalf("expected ErrPermanent when API key is missing, got %v", err)
		}

		status := http.StatusTooManyRequests
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"message":"rate limited"}`))
		}))
		defer srv.Close()

		p := email.NewResendProvider(email.ResendConfig{
			APIKey:      "re_secret_test",
			DefaultFrom: "onboarding@resend.dev",
			BaseURL:     srv.URL,
		})

		if _, err := p.Send(context.Background(), email.Message{To: "a@b.com", Subject: "Hi"}); !errors.Is(err, email.ErrTemporary) {
			t.Fatalf("expected ErrTemporary for 429, got %v", err)
		}

		status = http.StatusBadGateway
		if _, err := p.Send(context.Background(), email.Message{To: "a@b.com", Subject: "Hi"}); !errors.Is(err, email.ErrTemporary) {
			t.Fatalf("expected ErrTemporary for 502, got %v", err)
		}

		status = http.StatusUnprocessableEntity
		if _, err := p.Send(context.Background(), email.Message{To: "bad", Subject: "Hi"}); !errors.Is(err, email.ErrPermanent) {
			t.Fatalf("expected ErrPermanent for 422, got %v", err)
		}
	})
}
