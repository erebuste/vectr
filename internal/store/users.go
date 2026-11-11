package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type User struct {
	ID           int64
	Username     string
	PasswordHash string
	Role         string
	CreatedAt    time.Time
}

const userCols = "id, username, password_hash, role, created_at"

func scanUser(row pgx.Row) (User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role, &u.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

// CreateUser returns ErrTaken when the username exists.
func (s *Store) CreateUser(ctx context.Context, username, passwordHash, role string) (User, error) {
	u, err := scanUser(s.Pool.QueryRow(ctx,
		"INSERT INTO users (username, password_hash, role) VALUES ($1, $2, $3) RETURNING "+userCols,
		username, passwordHash, role))
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return User{}, ErrTaken
	}
	return u, err
}

func (s *Store) UserByName(ctx context.Context, username string) (User, error) {
	return scanUser(s.Pool.QueryRow(ctx, "SELECT "+userCols+" FROM users WHERE username = $1", username))
}

func (s *Store) UserByID(ctx context.Context, id int64) (User, error) {
	return scanUser(s.Pool.QueryRow(ctx, "SELECT "+userCols+" FROM users WHERE id = $1", id))
}

// SetUploadToken replaces the user's upload token with a new random one; only its SHA-256 is stored.
func (s *Store) SetUploadToken(ctx context.Context, userID int64) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	token := hex.EncodeToString(b)
	_, err := s.Pool.Exec(ctx, "UPDATE users SET token_hash = $2 WHERE id = $1", userID, hashToken(token))
	return token, err
}

func (s *Store) UserByUploadToken(ctx context.Context, token string) (User, error) {
	return scanUser(s.Pool.QueryRow(ctx, "SELECT "+userCols+" FROM users WHERE token_hash = $1", hashToken(token)))
}

func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.Pool.QueryRow(ctx, "SELECT count(*) FROM users").Scan(&n)
	return n, err
}
