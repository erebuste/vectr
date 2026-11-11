package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"time"
)

func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// CreateSession returns a new random token; only its SHA-256 is stored. now is passed in so
// callers control the clock.
func (s *Store) CreateSession(ctx context.Context, userID int64, now time.Time, ttl time.Duration) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	token := hex.EncodeToString(b)
	_, err := s.Pool.Exec(ctx, "INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ($1, $2, $3)",
		hashToken(token), userID, now.Add(ttl))
	return token, err
}

// UserBySession returns ErrNotFound for an unknown or expired (relative to now) token.
func (s *Store) UserBySession(ctx context.Context, token string, now time.Time) (User, error) {
	return scanUser(s.Pool.QueryRow(ctx,
		`SELECT u.id, u.username, u.password_hash, u.role, u.created_at
		 FROM sessions s JOIN users u ON u.id = s.user_id
		 WHERE s.token_hash = $1 AND s.expires_at > $2`, hashToken(token), now))
}

func (s *Store) DeleteSession(ctx context.Context, token string) error {
	_, err := s.Pool.Exec(ctx, "DELETE FROM sessions WHERE token_hash = $1", hashToken(token))
	return err
}

// DeleteOtherSessions signs the user out everywhere except the session keepToken.
func (s *Store) DeleteOtherSessions(ctx context.Context, userID int64, keepToken string) error {
	_, err := s.Pool.Exec(ctx, "DELETE FROM sessions WHERE user_id = $1 AND token_hash <> $2", userID, hashToken(keepToken))
	return err
}
