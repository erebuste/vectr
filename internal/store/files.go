package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type File struct {
	ID, UserID                     int64
	Name, OriginalName, Mime, Kind string
	Size                           int64
	Application, PasswordHash      *string
	MaxViews                       *int
	Views                          int
	ExpiresAt                      *time.Time
	DurationMS                     *int
	ThumbState                     string
	CreatedAt                      time.Time
}

// NewFile is a row to insert. CreatedAt nil means now() in the database.
type NewFile struct {
	UserID                         int64
	Name, OriginalName, Mime, Kind string
	Size                           int64
	Application, PasswordHash      *string
	MaxViews                       *int
	ExpiresAt                      *time.Time
	CreatedAt                      *time.Time
	Views                          int
}

const fileCols = `id, user_id, name, original_name, mime, kind, size, application, password_hash, max_views, views,
	expires_at, duration_ms, thumb_state, created_at`

func scanFile(row pgx.Row) (File, error) {
	var f File
	err := row.Scan(&f.ID, &f.UserID, &f.Name, &f.OriginalName, &f.Mime, &f.Kind, &f.Size, &f.Application,
		&f.PasswordHash, &f.MaxViews, &f.Views, &f.ExpiresAt, &f.DurationMS, &f.ThumbState, &f.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return File{}, ErrNotFound
	}
	return f, err
}

// InsertFile returns ErrTaken when the name exists. Images, GIFs and videos start with
// thumb_state 'pending', everything else 'none'.
func (s *Store) InsertFile(ctx context.Context, nf NewFile) (File, error) {
	thumb := "none"
	if nf.Kind == "image" || nf.Kind == "gif" || nf.Kind == "video" {
		thumb = "pending"
	}
	f, err := scanFile(s.Pool.QueryRow(ctx, `INSERT INTO files (user_id, name, original_name, mime, kind, size,
		application, password_hash, max_views, views, expires_at, thumb_state, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, COALESCE($13, now())) RETURNING `+fileCols,
		nf.UserID, nf.Name, nf.OriginalName, nf.Mime, nf.Kind, nf.Size, nf.Application, nf.PasswordHash,
		nf.MaxViews, nf.Views, nf.ExpiresAt, thumb, nf.CreatedAt))
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return File{}, ErrTaken
	}
	return f, err
}

func (s *Store) FileByName(ctx context.Context, name string) (File, error) {
	return scanFile(s.Pool.QueryRow(ctx, "SELECT "+fileCols+" FROM files WHERE name = $1", name))
}

func (s *Store) FileByID(ctx context.Context, id int64) (File, error) {
	return scanFile(s.Pool.QueryRow(ctx, "SELECT "+fileCols+" FROM files WHERE id = $1", id))
}

func (s *Store) SetThumb(ctx context.Context, id int64, state string, durationMS *int) error {
	_, err := s.Pool.Exec(ctx, "UPDATE files SET thumb_state = $2, duration_ms = $3 WHERE id = $1", id, state, durationMS)
	return err
}

func (s *Store) PendingThumbs(ctx context.Context) ([]int64, error) {
	rows, err := s.Pool.Query(ctx, "SELECT id FROM files WHERE thumb_state = 'pending' ORDER BY id")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

func (s *Store) DeleteFile(ctx context.Context, id int64) error {
	_, err := s.Pool.Exec(ctx, "DELETE FROM files WHERE id = $1", id)
	return err
}

// CountView adds one view unless the limit is reached; ok is false when no row changed.
func (s *Store) CountView(ctx context.Context, id int64) (ok bool, err error) {
	tag, err := s.Pool.Exec(ctx, `UPDATE files SET views = views + 1
		WHERE id = $1 AND (max_views IS NULL OR views < max_views)`, id)
	return tag.RowsAffected() > 0, err
}

// DeadFiles are files that expired by now or whose views are used up.
func (s *Store) DeadFiles(ctx context.Context, now time.Time) ([]File, error) {
	rows, err := s.Pool.Query(ctx, "SELECT "+fileCols+` FROM files
		WHERE expires_at <= $1 OR (max_views IS NOT NULL AND views >= max_views)`, now)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (File, error) { return scanFile(r) })
}
