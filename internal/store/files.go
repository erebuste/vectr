package store

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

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
	KeepName                       bool // serve with Content-Disposition naming OriginalName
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
	KeepName                       bool
}

const fileCols = `id, user_id, name, original_name, mime, kind, size, application, password_hash, max_views, views,
	expires_at, duration_ms, thumb_state, keep_name, created_at`

func scanFile(row pgx.Row) (File, error) {
	var f File
	err := row.Scan(&f.ID, &f.UserID, &f.Name, &f.OriginalName, &f.Mime, &f.Kind, &f.Size, &f.Application,
		&f.PasswordHash, &f.MaxViews, &f.Views, &f.ExpiresAt, &f.DurationMS, &f.ThumbState, &f.KeepName, &f.CreatedAt)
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
		application, password_hash, max_views, views, expires_at, thumb_state, keep_name, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, COALESCE($14, now())) RETURNING `+fileCols,
		nf.UserID, nf.Name, nf.OriginalName, nf.Mime, nf.Kind, nf.Size, nf.Application, nf.PasswordHash,
		nf.MaxViews, nf.Views, nf.ExpiresAt, thumb, nf.KeepName, nf.CreatedAt))
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return File{}, ErrTaken
	}
	return f, err
}

func (s *Store) FileByName(ctx context.Context, name string) (File, error) {
	return scanFile(s.Pool.QueryRow(ctx, "SELECT "+fileCols+" FROM files WHERE name = $1", name))
}

// MissingFileNames returns the names that have no files row.
func (s *Store) MissingFileNames(ctx context.Context, names []string) ([]string, error) {
	if len(names) == 0 {
		return nil, nil
	}
	rows, err := s.Pool.Query(ctx, `SELECT n FROM unnest($1::text[]) AS n
		WHERE NOT EXISTS (SELECT 1 FROM files WHERE name = n)`, names)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func (s *Store) FileByID(ctx context.Context, id int64) (File, error) {
	return scanFile(s.Pool.QueryRow(ctx, "SELECT "+fileCols+" FROM files WHERE id = $1", id))
}

func (s *Store) SetThumb(ctx context.Context, id int64, state string, durationMS *int) error {
	_, err := s.Pool.Exec(ctx, "UPDATE files SET thumb_state = $2, duration_ms = $3 WHERE id = $1", id, state, durationMS)
	return err
}

// PendingThumbsPage is up to limit pending thumbnail ids above after and at most upper, in id order.
func (s *Store) PendingThumbsPage(ctx context.Context, after, upper int64, limit int) ([]int64, error) {
	rows, err := s.Pool.Query(ctx, "SELECT id FROM files WHERE thumb_state = 'pending' AND id > $1 AND id <= $2 ORDER BY id LIMIT $3", after, upper, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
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

type FileQuery struct {
	UserID        int64
	Kind, Sort, Q string
	Before        *time.Time
	Cursor        string
	Limit         int
}

type Group struct {
	Key   *string `json:"key"`
	Count int     `json:"count"`
}

var ErrInvalidCursor = errors.New("The cursor is not valid.")

type fileCursor struct {
	Sort        string    `json:"sort"`
	CreatedAt   time.Time `json:"createdAt"`
	ID          int64     `json:"id"`
	Application *string   `json:"application"`
}

func decodeFileCursor(encoded, sort string) (fileCursor, error) {
	var c fileCursor
	data, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
	if err != nil || !utf8.Valid(data) || json.Unmarshal(data, &c) != nil || c.Sort != sort || c.ID <= 0 || c.CreatedAt.IsZero() {
		return fileCursor{}, ErrInvalidCursor
	}
	// A missing application is not a null sort key. Require the complete cursor schema.
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil || len(fields) != 4 || fields["application"] == nil {
		return fileCursor{}, ErrInvalidCursor
	}
	if c.Application != nil && strings.ContainsRune(*c.Application, 0) {
		return fileCursor{}, ErrInvalidCursor
	}
	return c, nil
}

// fileWhere keeps ownership and literal substring search identical for lists, counts and groups.
func fileWhere(userID int64, kind, q string) (string, []any) {
	where, args := "user_id = $1", []any{userID}
	if kind != "" {
		args = append(args, kind)
		where += fmt.Sprintf(" AND kind = $%d", len(args))
	}
	if q != "" {
		pattern := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q) + "%"
		args = append(args, pattern)
		where += fmt.Sprintf(` AND (name ILIKE $%d ESCAPE '\' OR original_name ILIKE $%d ESCAPE '\')`, len(args), len(args))
	}
	return where, args
}

// ListFiles uses a lookahead row to return a cursor only when another page exists.
func (s *Store) ListFiles(ctx context.Context, q FileQuery) ([]File, string, error) {
	if q.Sort == "" {
		q.Sort = "date"
	}
	if q.Sort != "date" && q.Sort != "application" {
		return nil, "", errors.New("unknown file sort")
	}
	if q.Sort == "application" && q.Before != nil {
		return nil, "", errors.New("before requires date sort")
	}
	if q.Limit == 0 {
		q.Limit = 60
	}
	if q.Limit < 1 {
		q.Limit = 1
	}
	if q.Limit > 200 {
		q.Limit = 200
	}
	where, args := fileWhere(q.UserID, q.Kind, q.Q)
	if q.Before != nil {
		args = append(args, *q.Before)
		where += fmt.Sprintf(" AND created_at < $%d", len(args))
	}
	if q.Cursor != "" {
		c, err := decodeFileCursor(q.Cursor, q.Sort)
		if err != nil {
			return nil, "", err
		}
		args = append(args, c.CreatedAt, c.ID)
		older := fmt.Sprintf("(created_at, id) < ($%d, $%d)", len(args)-1, len(args))
		if q.Sort == "date" {
			where += " AND " + older
		} else if c.Application == nil {
			// Once inside NULLS LAST, only older rows in the null partition follow.
			where += " AND application IS NULL AND " + older
		} else {
			args = append(args, *c.Application)
			where += fmt.Sprintf(" AND (application > $%d OR application IS NULL OR (application = $%d AND %s))", len(args), len(args), older)
		}
	}
	order := "created_at DESC, id DESC"
	if q.Sort == "application" {
		order = "application ASC NULLS LAST, " + order
	}
	args = append(args, q.Limit+1)
	rows, err := s.Pool.Query(ctx, "SELECT "+fileCols+" FROM files WHERE "+where+" ORDER BY "+order+fmt.Sprintf(" LIMIT $%d", len(args)), args...)
	if err != nil {
		return nil, "", err
	}
	files, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (File, error) { return scanFile(r) })
	if err != nil {
		return nil, "", err
	}
	next := ""
	if len(files) > q.Limit {
		files = files[:q.Limit]
		last := files[len(files)-1]
		data, err := json.Marshal(fileCursor{Sort: q.Sort, CreatedAt: last.CreatedAt, ID: last.ID, Application: last.Application})
		if err != nil {
			return nil, "", err
		}
		next = base64.RawURLEncoding.EncodeToString(data)
	}
	return files, next, nil
}

func (s *Store) CountByKind(ctx context.Context, userID int64, q string) (map[string]int, error) {
	counts := map[string]int{"all": 0, "image": 0, "gif": 0, "video": 0, "text": 0, "other": 0}
	where, args := fileWhere(userID, "", q)
	rows, err := s.Pool.Query(ctx, "SELECT kind, count(*) FROM files WHERE "+where+" GROUP BY kind", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind string
		var count int
		if err := rows.Scan(&kind, &count); err != nil {
			return nil, err
		}
		counts[kind] = count
		counts["all"] += count
	}
	return counts, rows.Err()
}

func (s *Store) GroupFiles(ctx context.Context, userID int64, by, kind, q, tz string) ([]Group, error) {
	where, args := fileWhere(userID, kind, q)
	key := "application"
	if by != "application" {
		var format string
		switch by {
		case "week":
			format = "YYYY-MM-DD"
		case "month":
			format = "YYYY-MM"
		case "year":
			format = "YYYY"
		default:
			return nil, errors.New("unknown file grouping")
		}
		args = append(args, tz)
		// by and format are allowlisted above; the zone remains a bound value.
		key = fmt.Sprintf("to_char(date_trunc('%s', created_at AT TIME ZONE $%d), '%s')", by, len(args), format)
	}
	order := "key DESC"
	if by == "application" {
		order = "key ASC NULLS LAST"
	}
	rows, err := s.Pool.Query(ctx, "SELECT "+key+" AS key, count(*) FROM files WHERE "+where+" GROUP BY 1 ORDER BY "+order, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Group, error) {
		var g Group
		err := r.Scan(&g.Key, &g.Count)
		return g, err
	})
}

type FileTypeStats struct {
	Ext   string `json:"ext"`
	Files int64  `json:"files"`
	Bytes int64  `json:"bytes"`
}

type FileStats struct {
	Files int64           `json:"files"`
	Bytes int64           `json:"bytes"`
	Types []FileTypeStats `json:"types"`
}

// StatsFor aggregates by the last extension of the stored name in one query.
// A nil userID includes every user's files.
func (s *Store) StatsFor(ctx context.Context, userID *int64) (FileStats, error) {
	stats := FileStats{Types: []FileTypeStats{}}
	rows, err := s.Pool.Query(ctx, `SELECT
		CASE WHEN strpos(name, '.') > 0 THEN lower(regexp_replace(name, '^.*\.', '')) ELSE 'none' END AS ext,
		count(*), sum(size)
		FROM files WHERE ($1::bigint IS NULL OR user_id = $1)
		GROUP BY 1 ORDER BY count(*) DESC, ext ASC`, userID)
	if err != nil {
		return FileStats{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var typ FileTypeStats
		if err := rows.Scan(&typ.Ext, &typ.Files, &typ.Bytes); err != nil {
			return FileStats{}, err
		}
		stats.Types = append(stats.Types, typ)
		stats.Files += typ.Files
		stats.Bytes += typ.Bytes
	}
	return stats, rows.Err()
}

// WalkUserFiles visits rows without buffering the account's files. The database
// connection remains held until the walk finishes; visit must not query the store.
func (s *Store) WalkUserFiles(ctx context.Context, userID int64, visit func(File) error) error {
	rows, err := s.Pool.Query(ctx, "SELECT "+fileCols+" FROM files WHERE user_id = $1 ORDER BY id", userID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		f, err := scanFile(rows)
		if err != nil {
			return err
		}
		if err := visit(f); err != nil {
			return err
		}
	}
	return rows.Err()
}
