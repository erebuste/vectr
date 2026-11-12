package store

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

var ErrInvalidInvite = errors.New("invalid invite")

type Invite struct {
	Code      string     `json:"code"`
	ExpiresAt *time.Time `json:"expiresAt"`
	UsedBy    *string    `json:"usedBy"`
	UsedAt    *time.Time `json:"usedAt"`
	CreatedAt time.Time  `json:"createdAt"`
}

func (s *Store) CreateInvite(ctx context.Context, creator int64, expiresAt *time.Time, now time.Time) (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	code := base64.RawURLEncoding.EncodeToString(b)
	_, err := s.Pool.Exec(ctx, "INSERT INTO invites (code, created_by, expires_at, created_at) VALUES ($1, $2, $3, $4)",
		code, creator, expiresAt, now)
	return code, err
}

func (s *Store) ListInvites(ctx context.Context) ([]Invite, error) {
	rows, err := s.Pool.Query(ctx, `SELECT i.code, i.expires_at, u.username, i.used_at, i.created_at
		FROM invites i LEFT JOIN users u ON u.id = i.used_by ORDER BY i.created_at DESC, i.code`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Invite, error) {
		var i Invite
		err := r.Scan(&i.Code, &i.ExpiresAt, &i.UsedBy, &i.UsedAt, &i.CreatedAt)
		return i, err
	})
}

func (s *Store) DeleteInvite(ctx context.Context, code string) error {
	_, err := s.Pool.Exec(ctx, "DELETE FROM invites WHERE code = $1", code)
	return err
}

// InviteUsable reports whether code could register now (Register still re-checks under a lock).
func (s *Store) InviteUsable(ctx context.Context, code string, now time.Time) (bool, error) {
	var ok bool
	err := s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM invites WHERE code = $1 AND used_by IS NULL
		AND used_at IS NULL AND (expires_at IS NULL OR expires_at > $2))`, code, now).Scan(&ok)
	return ok, err
}

// Register claims the invite and creates the user in one transaction. Locking the invite
// before inserting also gives an invalid invite precedence over a taken username.
func (s *Store) Register(ctx context.Context, code, username, hash string, now time.Time) (User, error) {
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback(ctx)
	var locked string
	err = tx.QueryRow(ctx, `SELECT code FROM invites WHERE code = $1 AND used_by IS NULL
		AND used_at IS NULL AND (expires_at IS NULL OR expires_at > $2) FOR UPDATE`, code, now).Scan(&locked)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrInvalidInvite
	}
	if err != nil {
		return User{}, err
	}
	u, err := createUser(ctx, tx, username, hash, "user")
	if err != nil {
		return User{}, err
	}
	// used_at also prevents reuse after ON DELETE SET NULL clears used_by.
	err = tx.QueryRow(ctx, `UPDATE invites SET used_by = $2, used_at = $3
		WHERE code = $1 AND used_by IS NULL AND used_at IS NULL
		AND (expires_at IS NULL OR expires_at > $3) RETURNING code`, code, u.ID, now).Scan(&locked)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrInvalidInvite
	}
	if err != nil {
		return User{}, err
	}
	return u, tx.Commit(ctx)
}
