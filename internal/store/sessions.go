package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/jackc/pgx/v5"
)

func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// newToken is 32 random bytes in hex; callers store only hashToken of it.
func newToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// CreateSession returns a new random token; only its SHA-256 is stored. now is passed in so
// callers control the clock.
func (s *Store) CreateSession(ctx context.Context, userID int64, now time.Time, ttl time.Duration) (string, error) {
	token, err := newToken()
	if err != nil {
		return "", err
	}
	_, err = s.Pool.Exec(ctx, "INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ($1, $2, $3)",
		hashToken(token), userID, now.Add(ttl))
	return token, err
}

// UserBySession returns ErrNotFound for an unknown or expired (relative to now) token.
func (s *Store) UserBySession(ctx context.Context, token string, now time.Time) (User, error) {
	return scanUser(s.Pool.QueryRow(ctx,
		`SELECT u.id, u.username, u.password_hash, u.role, u.created_at, u.default_domain
		 FROM sessions s JOIN users u ON u.id = s.user_id
		 WHERE s.token_hash = $1 AND s.expires_at > $2`, hashToken(token), now))
}

func (s *Store) DeleteSession(ctx context.Context, token string) error {
	_, err := s.Pool.Exec(ctx, "DELETE FROM sessions WHERE token_hash = $1", hashToken(token))
	return err
}

// ChangePassword sets the password hash and signs the user out of every session except
// keepToken, in one transaction. An empty keepToken revokes all sessions.
func (s *Store) ChangePassword(ctx context.Context, userID int64, hash, keepToken string) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := changePassword(ctx, tx, userID, hash, keepToken); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func changePassword(ctx context.Context, tx pgx.Tx, userID int64, hash, keepToken string) error {
	if _, err := tx.Exec(ctx, "UPDATE users SET password_hash = $2 WHERE id = $1", userID, hash); err != nil {
		return err
	}
	if keepToken == "" {
		_, err := tx.Exec(ctx, "DELETE FROM sessions WHERE user_id = $1", userID)
		return err
	}
	_, err := tx.Exec(ctx, "DELETE FROM sessions WHERE user_id = $1 AND token_hash <> $2", userID, hashToken(keepToken))
	return err
}
