package repository

import "github.com/jackc/pgx/v5/pgtype"

type User struct {
	ID           pgtype.UUID
	Email        string
	PasswordHash string
	FullName     string
	CreatedAt    pgtype.Timestamptz
	UpdatedAt    pgtype.Timestamptz
}

type Project struct {
	ID             pgtype.UUID
	OrganizationID pgtype.UUID
	Name           string
	Description    string
	CreatedAt      pgtype.Timestamptz
	UpdatedAt      pgtype.Timestamptz
}

type Organization struct {
	ID        pgtype.UUID
	Name      string
	Slug      string
	CreatedAt pgtype.Timestamptz
	UpdatedAt pgtype.Timestamptz
}

type OrganizationMember struct {
	OrganizationID pgtype.UUID
	UserID         pgtype.UUID
	Email          string
	FullName       string
	Role           string
	JoinedAt       pgtype.Timestamptz
}

type OrganizationInvitation struct {
	ID             pgtype.UUID
	OrganizationID pgtype.UUID
	Email          string
	Role           string
	TokenHash      string
	InvitedBy      pgtype.UUID
	ExpiresAt      pgtype.Timestamptz
	AcceptedAt     pgtype.Timestamptz
	RevokedAt      pgtype.Timestamptz
	CreatedAt      pgtype.Timestamptz
}

type TaskComment struct {
	ID             pgtype.UUID
	OrganizationID pgtype.UUID
	TaskID         pgtype.UUID
	UserID         pgtype.UUID
	AuthorName     string
	Content        string
	CreatedAt      pgtype.Timestamptz
	UpdatedAt      pgtype.Timestamptz
}
