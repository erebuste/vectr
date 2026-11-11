package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// UploadDefaults are a user's saved upload choices; "" / nil means the server default.
type UploadDefaults struct {
	NameFormat string `json:"nameFormat,omitempty"`
	Convert    string `json:"convert,omitempty"`
	KeepName   *bool  `json:"keepName,omitempty"`
}

// UploadPrefs are a user's defaults for token uploads (App) and panel uploads (Manual).
type UploadPrefs struct {
	App    UploadDefaults `json:"app"`
	Manual UploadDefaults `json:"manual"`
}

func (s *Store) UploadPrefs(ctx context.Context, userID int64) (UploadPrefs, error) {
	var p UploadPrefs
	err := s.Pool.QueryRow(ctx, "SELECT upload_defaults FROM users WHERE id = $1", userID).Scan(&p)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

func (s *Store) SetUploadPrefs(ctx context.Context, userID int64, p UploadPrefs) error {
	tag, err := s.Pool.Exec(ctx, "UPDATE users SET upload_defaults = $2 WHERE id = $1", userID, p)
	if err == nil && tag.RowsAffected() == 0 {
		err = ErrNotFound
	}
	return err
}
