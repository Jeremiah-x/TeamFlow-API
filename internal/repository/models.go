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
