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
	ID            int64
	Username      string
	PasswordHash  string
	Role          string
	CreatedAt     time.Time
	DefaultDomain *string
}

const userCols = "id, username, password_hash, role, created_at, default_domain"

func scanUser(row pgx.Row) (User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Role, &u.CreatedAt, &u.DefaultDomain)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

// CreateUser returns ErrTaken when the username exists.
func (s *Store) CreateUser(ctx context.Context, username, passwordHash, role string) (User, error) {
	return createUser(ctx, s.Pool, username, passwordHash, role)
}

type userQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func createUser(ctx context.Context, q userQuerier, username, passwordHash, role string) (User, error) {
	u, err := scanUser(q.QueryRow(ctx,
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

var ErrLastAdmin = errors.New("there must be at least one admin")

type UserUsage struct {
	ID        int64     `json:"id"`
	Username  string    `json:"username"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"createdAt"`
	Files     int64     `json:"files"`
	Bytes     int64     `json:"bytes"`
}

func (s *Store) ListUsers(ctx context.Context) ([]UserUsage, error) {
	rows, err := s.Pool.Query(ctx, `SELECT u.id, u.username, u.role, u.created_at,
		count(f.id), COALESCE(sum(f.size), 0)::bigint
		FROM users u LEFT JOIN files f ON f.user_id = u.id GROUP BY u.id ORDER BY u.id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (UserUsage, error) {
		var u UserUsage
		err := r.Scan(&u.ID, &u.Username, &u.Role, &u.CreatedAt, &u.Files, &u.Bytes)
		return u, err
	})
}

// lockAdmins serializes admin mutations in a consistent order. The count is a separate
// statement so its Read Committed snapshot includes a mutation we may have waited for.
func lockAdmins(ctx context.Context, tx pgx.Tx) (int, error) {
	rows, err := tx.Query(ctx, "SELECT id FROM users WHERE role = 'admin' ORDER BY id FOR UPDATE")
	if err != nil {
		return 0, err
	}
	if _, err := pgx.CollectRows(rows, pgx.RowTo[int64]); err != nil {
		return 0, err
	}
	var count int
	err = tx.QueryRow(ctx, "SELECT count(*) FROM users WHERE role = 'admin'").Scan(&count)
	return count, err
}

// UpdateUser atomically changes role/password and revokes all sessions on a password reset.
// A nil field leaves its value unchanged; passwordHash must already be hashed.
func (s *Store) UpdateUser(ctx context.Context, id int64, role, passwordHash *string) error {
	if role != nil && *role != "admin" && *role != "user" {
		return errors.New("invalid role")
	}
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	admins, err := lockAdmins(ctx, tx)
	if err != nil {
		return err
	}
	u, err := scanUser(tx.QueryRow(ctx, "SELECT "+userCols+" FROM users WHERE id = $1 FOR UPDATE", id))
	if err != nil {
		return err
	}
	if u.Role == "admin" && role != nil && *role == "user" && admins <= 1 {
		return ErrLastAdmin
	}
	if role != nil {
		if _, err := tx.Exec(ctx, "UPDATE users SET role = $2 WHERE id = $1", id, *role); err != nil {
			return err
		}
	}
	if passwordHash != nil {
		if err := changePassword(ctx, tx, id, *passwordHash, ""); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// DeleteUser returns disk names only after the cascading database deletion commits.
// Locking the target also blocks new file inserts through their foreign-key checks.
func (s *Store) DeleteUser(ctx context.Context, id int64) ([]string, error) {
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	admins, err := lockAdmins(ctx, tx)
	if err != nil {
		return nil, err
	}
	u, err := scanUser(tx.QueryRow(ctx, "SELECT "+userCols+" FROM users WHERE id = $1 FOR UPDATE", id))
	if err != nil {
		return nil, err
	}
	if u.Role == "admin" && admins <= 1 {
		return nil, ErrLastAdmin
	}
	rows, err := tx.Query(ctx, "SELECT name FROM files WHERE user_id = $1", id)
	if err != nil {
		return nil, err
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM users WHERE id = $1", id); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return names, nil
}
