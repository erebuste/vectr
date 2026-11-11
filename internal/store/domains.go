package store

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrPrimary       = errors.New("the primary domain cannot be removed")
	ErrInvalidDomain = errors.New("domain is not valid")
)

type Domain struct {
	Origin    string    `json:"origin"`
	IsPrimary bool      `json:"isPrimary"`
	CreatedAt time.Time `json:"createdAt"`
}

// NormalizeOrigin accepts only an HTTP(S) origin, optionally ending in a slash.
func NormalizeOrigin(origin string) (string, error) {
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Hostname() == "" ||
		(u.Path != "" && u.Path != "/") || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery ||
		strings.Contains(origin, "#") || u.User != nil || u.Opaque != "" {
		return "", ErrInvalidDomain
	}
	return strings.ToLower(u.Scheme + "://" + u.Host), nil
}

func (s *Store) Domains(ctx context.Context) ([]Domain, error) {
	rows, err := s.Pool.Query(ctx, "SELECT origin, is_primary, created_at FROM domains ORDER BY is_primary DESC, origin")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	domains := []Domain{}
	for rows.Next() {
		var d Domain
		if err := rows.Scan(&d.Origin, &d.IsPrimary, &d.CreatedAt); err != nil {
			return nil, err
		}
		domains = append(domains, d)
	}
	return domains, rows.Err()
}

func (s *Store) AddDomain(ctx context.Context, origin string) error {
	origin, err := NormalizeOrigin(origin)
	if err != nil {
		return err
	}
	_, err = s.Pool.Exec(ctx, "INSERT INTO domains (origin) VALUES ($1)", origin)
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return ErrTaken
	}
	return err
}

func (s *Store) RemoveDomain(ctx context.Context, origin string) error {
	origin, err := NormalizeOrigin(origin)
	if err != nil {
		return err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// Serialize primary changes and deletion, including first-start seeding.
	if _, err := tx.Exec(ctx, "LOCK TABLE domains IN SHARE ROW EXCLUSIVE MODE"); err != nil {
		return err
	}
	var primary bool
	if err := tx.QueryRow(ctx, "SELECT is_primary FROM domains WHERE origin=$1", origin).Scan(&primary); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if primary {
		return ErrPrimary
	}
	if _, err := tx.Exec(ctx, "DELETE FROM domains WHERE origin=$1", origin); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) SetPrimary(ctx context.Context, origin string) error {
	origin, err := NormalizeOrigin(origin)
	if err != nil {
		return err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "LOCK TABLE domains IN SHARE ROW EXCLUSIVE MODE"); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "UPDATE domains SET is_primary=false WHERE is_primary"); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, "UPDATE domains SET is_primary=true WHERE origin=$1", origin)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return tx.Commit(ctx)
}

// SetUserDomain clears the preference when origin is nil; the FK protects concurrent removal.
func (s *Store) SetUserDomain(ctx context.Context, userID int64, origin *string) error {
	if origin != nil {
		normalized, err := NormalizeOrigin(*origin)
		if err != nil {
			return err
		}
		origin = &normalized
	}
	tag, err := s.Pool.Exec(ctx, "UPDATE users SET default_domain=$2 WHERE id=$1", userID, origin)
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23503" {
		return ErrNotFound
	}
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}
