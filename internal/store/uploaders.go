package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// UploaderSettings are an uploader's own upload options; an empty or nil field means "Default"
// (the user's App uploads defaults). PasswordHash is already hashed.
type UploaderSettings struct {
	NameFormat   string `json:"nameFormat,omitempty"`
	Convert      string `json:"convert,omitempty"`
	Domain       string `json:"domain,omitempty"`
	Expires      string `json:"expires,omitempty"`
	PasswordHash string `json:"passwordHash,omitempty"`
	KeepName     *bool  `json:"keepName,omitempty"`
	MaxViews     *int   `json:"maxViews,omitempty"`
}

// Uploader is one named upload token of a user (a ShareX config) with its own settings.
type Uploader struct {
	ID         int64
	UserID     int64
	Name       string
	Settings   UploaderSettings
	CreatedAt  time.Time
	LastUsedAt *time.Time
}

const uploaderCols = "id, user_id, name, settings, created_at, last_used_at"

func scanUploader(row pgx.Row) (Uploader, error) {
	var u Uploader
	err := row.Scan(&u.ID, &u.UserID, &u.Name, &u.Settings, &u.CreatedAt, &u.LastUsedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Uploader{}, ErrNotFound
	}
	return u, err
}

// CreateUploader returns the new uploader and its token; only the token's SHA-256 is stored.
func (s *Store) CreateUploader(ctx context.Context, userID int64, name string, settings UploaderSettings) (Uploader, string, error) {
	token, err := newToken()
	if err != nil {
		return Uploader{}, "", err
	}
	u, err := scanUploader(s.Pool.QueryRow(ctx,
		"INSERT INTO uploaders (user_id, name, token_hash, settings) VALUES ($1, $2, $3, $4) RETURNING "+uploaderCols,
		userID, name, hashToken(token), settings))
	return u, token, err
}

// UploaderByToken returns the uploader and its user, and records now as its last use (never
// moving it backwards when requests finish out of order).
func (s *Store) UploaderByToken(ctx context.Context, token string, now time.Time) (Uploader, User, error) {
	var up Uploader
	var u User
	err := s.Pool.QueryRow(ctx, `WITH up AS (UPDATE uploaders SET last_used_at = GREATEST(last_used_at, $2)
			WHERE token_hash = $1 RETURNING *)
		SELECT up.id, up.user_id, up.name, up.settings, up.created_at, up.last_used_at,
			u.id, u.username, u.password_hash, u.role, u.created_at, u.default_domain
		FROM up JOIN users u ON u.id = up.user_id`, hashToken(token), now).Scan(
		&up.ID, &up.UserID, &up.Name, &up.Settings, &up.CreatedAt, &up.LastUsedAt,
		&u.ID, &u.Username, &u.PasswordHash, &u.Role, &u.CreatedAt, &u.DefaultDomain)
	if errors.Is(err, pgx.ErrNoRows) {
		return Uploader{}, User{}, ErrNotFound
	}
	return up, u, err
}

func (s *Store) ListUploaders(ctx context.Context, userID int64) ([]Uploader, error) {
	rows, err := s.Pool.Query(ctx, "SELECT "+uploaderCols+" FROM uploaders WHERE user_id = $1 ORDER BY id", userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Uploader, error) { return scanUploader(r) })
}

// UpdateUploader applies change to the user's uploader id and saves its name and settings.
func (s *Store) UpdateUploader(ctx context.Context, userID, id int64, change func(*Uploader)) (Uploader, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return Uploader{}, err
	}
	defer tx.Rollback(ctx)
	u, err := scanUploader(tx.QueryRow(ctx,
		"SELECT "+uploaderCols+" FROM uploaders WHERE id = $1 AND user_id = $2 FOR UPDATE", id, userID))
	if err != nil {
		return Uploader{}, err
	}
	change(&u)
	if _, err := tx.Exec(ctx, "UPDATE uploaders SET name = $2, settings = $3 WHERE id = $1", id, u.Name, u.Settings); err != nil {
		return Uploader{}, err
	}
	return u, tx.Commit(ctx)
}

// DeleteUploader stops the uploader's token at once; ErrNotFound if the user has no such uploader.
func (s *Store) DeleteUploader(ctx context.Context, userID, id int64) error {
	tag, err := s.Pool.Exec(ctx, "DELETE FROM uploaders WHERE id = $1 AND user_id = $2", id, userID)
	if err == nil && tag.RowsAffected() == 0 {
		err = ErrNotFound
	}
	return err
}

// SetUploadToken gives the user's "Default" uploader a new token, creating that uploader if
// absent. Kept for the panel's POST /api/me/token until Task 15 (ruling P2). The user row lock
// serializes rotations, so two of them can't each create a Default.
func (s *Store) SetUploadToken(ctx context.Context, userID int64) (string, error) {
	token, err := newToken()
	if err != nil {
		return "", err
	}
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	if err := tx.QueryRow(ctx, "SELECT id FROM users WHERE id = $1 FOR UPDATE", userID).Scan(new(int64)); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ErrNotFound
		}
		return "", err
	}
	// Read Committed: this statement's snapshot is taken after the lock, so it sees a Default
	// created by the rotation we waited for.
	if _, err := tx.Exec(ctx, `WITH up AS (UPDATE uploaders SET token_hash = $2
			WHERE id = (SELECT min(id) FROM uploaders WHERE user_id = $1 AND name = 'Default') RETURNING 1)
		INSERT INTO uploaders (user_id, name, token_hash) SELECT $1, 'Default', $2 WHERE NOT EXISTS (SELECT 1 FROM up)`,
		userID, hashToken(token)); err != nil {
		return "", err
	}
	return token, tx.Commit(ctx)
}
