package service_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jeremiah-x2/teamflow-api/internal/email"
	"github.com/jeremiah-x2/teamflow-api/internal/jobs"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
	"github.com/jeremiah-x2/teamflow-api/internal/service"
)

type fakeEmailProvider struct {
	sentMessages []email.Message
	result       email.SendResult
	err          error
}

func (f *fakeEmailProvider) Send(ctx context.Context, msg email.Message) (email.SendResult, error) {
	f.sentMessages = append(f.sentMessages, msg)
	if f.err != nil {
		return email.SendResult{}, f.err
	}
	return f.result, nil
}

func sha256Hex(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func TestInvitationService_OutboxAndEmailDelivery(t *testing.T) {
	ctx := context.Background()
	adminID := "11111111-1111-1111-1111-111111111111"
	orgID := "22222222-2222-2222-2222-222222222222"
	invID := "33333333-3333-3333-3333-333333333333"

	var orgUUID, invUUID pgtype.UUID
	_ = orgUUID.Scan(orgID)
	_ = invUUID.Scan(invID)

	t.Run("InviteMember with outbox omits raw token from response and enqueues invitation:send", func(t *testing.T) {
		invRepo := &FakeInvitationRepository{}
		orgReader := &FakeTaskOrgReader{Role: "admin"}
		outboxRec := &fakeOutboxRecorder{}

		srv := service.NewInvitationService(invRepo, &FakeInvitationUserReader{}, orgReader).
			WithOutbox(nil, outboxRec)

		res, err := srv.InviteMember(ctx, adminID, orgID, "invitee@example.com", "member")
		if err != nil {
			t.Fatalf("InviteMember failed: %v", err)
		}
		if res.RawToken != "" {
			t.Fatalf("expected raw token omitted from HTTP result when outbox is active, got %q", res.RawToken)
		}
		if res.DeliveryStatus != repository.InvitationDeliveryPending {
			t.Fatalf("expected delivery status pending, got %q", res.DeliveryStatus)
		}
		if len(outboxRec.events) != 1 || outboxRec.events[0].EventType != jobs.TypeInvitationSend {
			t.Fatalf("expected 1 invitation:send outbox event, got %+v", outboxRec.events)
		}

		var payload jobs.SendInvitationEmailPayload
		if err := json.Unmarshal(outboxRec.events[0].Payload, &payload); err != nil {
			t.Fatalf("unmarshal payload: %v", err)
		}
		if payload.RawToken == "" || sha256Hex(payload.RawToken) != invRepo.CreatedInv.TokenHash {
			t.Fatal("outbox payload raw_token does not match stored SHA-256 hash")
		}
	})

	t.Run("ProcessInvitationSend delivers email, sets idempotency key, and marks sent", func(t *testing.T) {
		rawToken := "secret-invite-token"
		invRepo := &FakeInvitationRepository{
			Invitation: &repository.OrganizationInvitation{
				ID:               invUUID,
				OrganizationID:   orgUUID,
				OrganizationName: "Acme Corp",
				Email:            "invitee@example.com",
				Role:             "admin",
				TokenHash:        sha256Hex(rawToken),
				ExpiresAt:        pgtype.Timestamptz{Time: time.Now().UTC().Add(48 * time.Hour), Valid: true},
				DeliveryStatus:   repository.InvitationDeliveryPending,
			},
		}
		provider := &fakeEmailProvider{result: email.SendResult{ProviderMessageID: "re_msg_42"}}
		srv := service.NewInvitationService(invRepo, &FakeInvitationUserReader{}, &FakeTaskOrgReader{}).
			WithEmail(provider, "noreply@teamflow.dev", "https://app.teamflow.dev")

		err := srv.ProcessInvitationSend(ctx, jobs.SendInvitationEmailPayload{
			InvitationID: invID,
			RawToken:     rawToken,
		})
		if err != nil {
			t.Fatalf("ProcessInvitationSend failed: %v", err)
		}

		if len(provider.sentMessages) != 1 {
			t.Fatalf("expected 1 sent email, got %d", len(provider.sentMessages))
		}
		msg := provider.sentMessages[0]
		if msg.To != "invitee@example.com" || msg.From != "noreply@teamflow.dev" || msg.IdempotencyKey != "invitation:"+invID {
			t.Fatalf("unexpected email message metadata: %+v", msg)
		}
		if !strings.Contains(msg.HTML, "https://app.teamflow.dev/invitations/"+rawToken) {
			t.Fatalf("expected invite accept URL in email HTML")
		}
		if len(invRepo.SentCalls) != 1 || invRepo.SentCalls[0].MsgID != "re_msg_42" {
			t.Fatalf("expected MarkInvitationDeliverySent with re_msg_42, got %+v", invRepo.SentCalls)
		}
	})

	t.Run("ProcessInvitationSend is idempotent when already sent", func(t *testing.T) {
		rawToken := "secret-invite-token"
		invRepo := &FakeInvitationRepository{
			Invitation: &repository.OrganizationInvitation{
				ID:             invUUID,
				OrganizationID: orgUUID,
				Email:          "invitee@example.com",
				Role:           "member",
				TokenHash:      sha256Hex(rawToken),
				ExpiresAt:      pgtype.Timestamptz{Time: time.Now().UTC().Add(48 * time.Hour), Valid: true},
				DeliveryStatus: repository.InvitationDeliverySent,
			},
		}
		provider := &fakeEmailProvider{}
		srv := service.NewInvitationService(invRepo, &FakeInvitationUserReader{}, &FakeTaskOrgReader{}).
			WithEmail(provider, "noreply@teamflow.dev", "https://app.teamflow.dev")

		if err := srv.ProcessInvitationSend(ctx, jobs.SendInvitationEmailPayload{InvitationID: invID, RawToken: rawToken}); err != nil {
			t.Fatalf("expected idempotent no-op, got %v", err)
		}
		if len(provider.sentMessages) != 0 {
			t.Fatalf("expected 0 provider sends on duplicate job when already sent")
		}
	})

	t.Run("ProcessInvitationSend classifies permanent vs temporary failures", func(t *testing.T) {
		rawToken := "secret-invite-token"
		newPendingInv := func() *repository.OrganizationInvitation {
			return &repository.OrganizationInvitation{
				ID:             invUUID,
				OrganizationID: orgUUID,
				Email:          "invitee@example.com",
				Role:           "member",
				TokenHash:      sha256Hex(rawToken),
				ExpiresAt:      pgtype.Timestamptz{Time: time.Now().UTC().Add(48 * time.Hour), Valid: true},
				DeliveryStatus: repository.InvitationDeliveryPending,
			}
		}

		// Temporary failure -> retries (NOT SkipRetry) + marks failed attempt.
		invRepoTemp := &FakeInvitationRepository{Invitation: newPendingInv()}
		providerTemp := &fakeEmailProvider{err: fmt.Errorf("%w: 429 rate limit", email.ErrTemporary)}
		srvTemp := service.NewInvitationService(invRepoTemp, &FakeInvitationUserReader{}, &FakeTaskOrgReader{}).
			WithEmail(providerTemp, "noreply@teamflow.dev", "https://app.teamflow.dev")

		err := srvTemp.ProcessInvitationSend(ctx, jobs.SendInvitationEmailPayload{InvitationID: invID, RawToken: rawToken})
		if err == nil || errors.Is(err, asynq.SkipRetry) {
			t.Fatalf("expected retryable error on ErrTemporary, got %v", err)
		}
		if len(invRepoTemp.FailedCalls) != 1 {
			t.Fatalf("expected MarkInvitationDeliveryFailed called once")
		}

		// Permanent failure -> SkipRetry + marks failed.
		invRepoPerm := &FakeInvitationRepository{Invitation: newPendingInv()}
		providerPerm := &fakeEmailProvider{err: fmt.Errorf("%w: 422 invalid address", email.ErrPermanent)}
		srvPerm := service.NewInvitationService(invRepoPerm, &FakeInvitationUserReader{}, &FakeTaskOrgReader{}).
			WithEmail(providerPerm, "noreply@teamflow.dev", "https://app.teamflow.dev")

		err = srvPerm.ProcessInvitationSend(ctx, jobs.SendInvitationEmailPayload{InvitationID: invID, RawToken: rawToken})
		if !errors.Is(err, asynq.SkipRetry) {
			t.Fatalf("expected asynq.SkipRetry on ErrPermanent, got %v", err)
		}

		// Revoked invitation -> SkipRetry without calling EmailProvider.
		revoked := newPendingInv()
		revoked.RevokedAt = pgtype.Timestamptz{Time: time.Now().UTC(), Valid: true}
		invRepoRevoked := &FakeInvitationRepository{Invitation: revoked}
		providerRevoked := &fakeEmailProvider{}
		srvRevoked := service.NewInvitationService(invRepoRevoked, &FakeInvitationUserReader{}, &FakeTaskOrgReader{}).
			WithEmail(providerRevoked, "noreply@teamflow.dev", "https://app.teamflow.dev")

		err = srvRevoked.ProcessInvitationSend(ctx, jobs.SendInvitationEmailPayload{InvitationID: invID, RawToken: rawToken})
		if !errors.Is(err, asynq.SkipRetry) || len(providerRevoked.sentMessages) != 0 {
			t.Fatalf("expected SkipRetry and zero sends for revoked invitation, err=%v sends=%d", err, len(providerRevoked.sentMessages))
		}
	})

	t.Run("GetInvitationByToken validates status and expiration", func(t *testing.T) {
		rawToken := "preview-token"
		invRepo := &FakeInvitationRepository{
			Invitation: &repository.OrganizationInvitation{
				ID:               invUUID,
				OrganizationID:   orgUUID,
				OrganizationName: "Acme Corp",
				Email:            "invitee@example.com",
				Role:             "member",
				TokenHash:        sha256Hex(rawToken),
				ExpiresAt:        pgtype.Timestamptz{Time: time.Now().UTC().Add(time.Hour), Valid: true},
			},
		}
		srv := service.NewInvitationService(invRepo, &FakeInvitationUserReader{}, &FakeTaskOrgReader{})

		got, err := srv.GetInvitationByToken(ctx, rawToken)
		if err != nil || got.OrganizationName != "Acme Corp" {
			t.Fatalf("expected valid invitation preview, got %+v err=%v", got, err)
		}

		invRepo.Invitation.ExpiresAt = pgtype.Timestamptz{Time: time.Now().UTC().Add(-time.Minute), Valid: true}
		if _, err := srv.GetInvitationByToken(ctx, rawToken); !errors.Is(err, service.ErrInvitationExpired) {
			t.Fatalf("expected ErrInvitationExpired, got %v", err)
		}

		invRepo.Invitation.RevokedAt = pgtype.Timestamptz{Time: time.Now().UTC(), Valid: true}
		if _, err := srv.GetInvitationByToken(ctx, rawToken); !errors.Is(err, service.ErrInvitationRevoked) {
			t.Fatalf("expected ErrInvitationRevoked, got %v", err)
		}
	})
}
