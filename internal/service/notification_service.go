package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jeremiah-x2/teamflow-api/internal/jobs"
	"github.com/jeremiah-x2/teamflow-api/internal/repository"
)

const (
	DefaultNotificationLimit = 20
	MaxNotificationLimit     = 100
)

var (
	ErrInvalidNotificationID = errors.New("invalid notification ID")
	ErrNotificationNotFound  = errors.New("notification not found")
)

type NotificationRepository interface {
	CreateNotification(ctx context.Context, notif repository.Notification) (*repository.Notification, error)
	ListUserNotifications(ctx context.Context, filter repository.NotificationListFilter) ([]repository.Notification, int, error)
	MarkNotificationRead(ctx context.Context, organizationID, userID, notificationID string) (*repository.Notification, error)
}

type NotificationOrgReader interface {
	GetMemberRole(ctx context.Context, userID, organizationID string) (string, error)
}

type ListNotificationsInput struct {
	OrganizationID string
	UserID         string
	UnreadOnly     bool
	Limit          *int
	Offset         *int
}

type NotificationListResult struct {
	Items  []repository.Notification
	Limit  int
	Offset int
	Total  int
}

type NotificationService struct {
	repo      NotificationRepository
	orgReader NotificationOrgReader
}

func NewNotificationService(repo NotificationRepository, orgReader NotificationOrgReader) *NotificationService {
	return &NotificationService{
		repo:      repo,
		orgReader: orgReader,
	}
}

func (s *NotificationService) ListNotifications(ctx context.Context, input ListNotificationsInput) (*NotificationListResult, error) {
	orgUUID, err := parseUUIDString(input.OrganizationID, ErrInvalidOrganizationID)
	if err != nil {
		return nil, err
	}

	userUUID, err := parseUUIDString(input.UserID, ErrInvalidUserID)
	if err != nil {
		return nil, err
	}

	limit, offset, err := parsePagination(input.Limit, input.Offset, DefaultNotificationLimit, MaxNotificationLimit)
	if err != nil {
		return nil, err
	}

	items, total, err := s.repo.ListUserNotifications(ctx, repository.NotificationListFilter{
		OrganizationID: orgUUID.String(),
		UserID:         userUUID.String(),
		UnreadOnly:     input.UnreadOnly,
		Limit:          limit,
		Offset:         offset,
	})
	if err != nil {
		return nil, fmt.Errorf("list notifications: %w", err)
	}

	return &NotificationListResult{
		Items:  items,
		Limit:  limit,
		Offset: offset,
		Total:  total,
	}, nil
}

func (s *NotificationService) MarkAsRead(
	ctx context.Context,
	organizationID, userID, notificationID string,
) (*repository.Notification, error) {
	orgUUID, err := parseUUIDString(organizationID, ErrInvalidOrganizationID)
	if err != nil {
		return nil, err
	}

	userUUID, err := parseUUIDString(userID, ErrInvalidUserID)
	if err != nil {
		return nil, err
	}

	notifUUID, err := parseUUIDString(notificationID, ErrInvalidNotificationID)
	if err != nil {
		return nil, err
	}

	updated, err := s.repo.MarkNotificationRead(ctx, orgUUID.String(), userUUID.String(), notifUUID.String())
	if err != nil {
		if errors.Is(err, repository.ErrNotificationNotFound) {
			return nil, ErrNotificationNotFound
		}
		return nil, fmt.Errorf("mark notification as read: %w", err)
	}

	return updated, nil
}

// ProcessNotification implements jobs/handlers.NotificationProcessor, persisting in-app notifications idempotently.
func (s *NotificationService) ProcessNotification(ctx context.Context, payload jobs.ProcessNotificationPayload) error {
	orgUUID, err := parseUUIDString(payload.OrganizationID, ErrInvalidOrganizationID)
	if err != nil {
		return fmt.Errorf("%w: %v", asynq.SkipRetry, err)
	}

	userUUID, err := parseUUIDString(payload.UserID, ErrInvalidUserID)
	if err != nil {
		return fmt.Errorf("%w: %v", asynq.SkipRetry, err)
	}

	var sourceEventUUID pgtype.UUID
	if strings.TrimSpace(payload.OutboxEventID) != "" {
		parsedEventID, err := parseUUIDString(payload.OutboxEventID, ErrInvalidNotificationID)
		if err != nil {
			return fmt.Errorf("%w: invalid outbox_event_id: %v", asynq.SkipRetry, err)
		}
		sourceEventUUID = parsedEventID
	}

	if s.orgReader != nil {
		if _, err := s.orgReader.GetMemberRole(ctx, userUUID.String(), orgUUID.String()); err != nil {
			if errors.Is(err, repository.ErrMembershipNotFound) {
				return fmt.Errorf("%w: recipient is no longer an organization member", asynq.SkipRetry)
			}
			return fmt.Errorf("verify recipient organization membership: %w", err)
		}
	}

	title := strings.TrimSpace(payload.Title)
	if title == "" {
		title = payload.Type
	}
	body := strings.TrimSpace(payload.Body)
	if body == "" {
		body = title
	}

	dataMap := map[string]any{}
	if payload.EntityID != "" {
		dataMap["entity_id"] = payload.EntityID
	}
	if payload.ActorUserID != "" {
		dataMap["actor_user_id"] = payload.ActorUserID
	}
	dataBytes, err := json.Marshal(dataMap)
	if err != nil {
		return fmt.Errorf("%w: marshal notification data: %v", asynq.SkipRetry, err)
	}

	_, err = s.repo.CreateNotification(ctx, repository.Notification{
		OrganizationID: orgUUID,
		UserID:         userUUID,
		SourceEventID:  sourceEventUUID,
		Type:           payload.Type,
		Title:          title,
		Body:           body,
		Data:           dataBytes,
	})
	if err != nil {
		return fmt.Errorf("persist notification: %w", err)
	}

	return nil
}
