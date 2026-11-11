package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"

	"github.com/jackc/pgx/v5"
)

// Setting returns ErrNotFound for an unknown key.
func (s *Store) Setting(ctx context.Context, key string) (string, error) {
	var v string
	err := s.Pool.QueryRow(ctx, "SELECT value FROM settings WHERE key = $1", key).Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return v, err
}

func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO settings (key, value) VALUES ($1, $2)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, key, value)
	return err
}

// SetAdminSettings commits the public settings together; secret is never changed here.
func (s *Store) SetAdminSettings(ctx context.Context, base string, settings ServerSettings) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `INSERT INTO settings (key, value) VALUES ('link_base_url', $1)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, base); err != nil {
		return err
	}
	if err := setServerSettings(ctx, tx, settings); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// SeedSettings inserts the keys that are missing; existing values are kept.
func (s *Store) SeedSettings(ctx context.Context) error {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return err
	}
	for _, kv := range [][2]string{
		{"link_base_url", "https://i.tagged.icu"},
		{"max_upload_bytes", "10737418240"},
		{"secret", hex.EncodeToString(b)},
	} {
		if _, err := s.Pool.Exec(ctx, "INSERT INTO settings (key, value) VALUES ($1, $2) ON CONFLICT (key) DO NOTHING",
			kv[0], kv[1]); err != nil {
			return err
		}
	}
	return nil
}
