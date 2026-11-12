package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Upload is a split upload; its pieces live in Storage.UploadDir(ID) until it is finished.
// FileName is the finished file, kept so a retried complete gets the same reply.
type Upload struct {
	ID               string
	UserID           int64
	Filename         string
	Size, ChunkBytes int64
	Options          []byte // JSON
	CreatedAt        time.Time
	FileName         *string
	JobID            *int64 // the import job an import-purpose upload started, kept likewise
}

const uploadCols = "id::text, user_id, filename, size, chunk_bytes, options, created_at, file_name, job_id"

func scanUpload(row pgx.Row) (Upload, error) {
	var u Upload
	err := row.Scan(&u.ID, &u.UserID, &u.Filename, &u.Size, &u.ChunkBytes, &u.Options, &u.CreatedAt, &u.FileName, &u.JobID)
	var pe *pgconn.PgError
	if errors.Is(err, pgx.ErrNoRows) || (errors.As(err, &pe) && pe.Code == "22P02") { // 22P02: id is not a uuid
		return Upload{}, ErrNotFound
	}
	return u, err
}

func (s *Store) CreateUpload(ctx context.Context, userID int64, filename string, size, chunkBytes int64,
	options []byte) (Upload, error) {
	return scanUpload(s.Pool.QueryRow(ctx, `INSERT INTO uploads (id, user_id, filename, size, chunk_bytes, options)
		VALUES (gen_random_uuid(), $1, $2, $3, $4, $5) RETURNING `+uploadCols, userID, filename, size, chunkBytes, options))
}

// UploadByID returns ErrNotFound for an unknown id or one that is not a UUID.
func (s *Store) UploadByID(ctx context.Context, id string) (Upload, error) {
	return scanUpload(s.Pool.QueryRow(ctx, "SELECT "+uploadCols+" FROM uploads WHERE id = $1", id))
}

// FinishUpload records the file a split upload became.
func (s *Store) FinishUpload(ctx context.Context, id, fileName string) error {
	_, err := s.Pool.Exec(ctx, "UPDATE uploads SET file_name = $2 WHERE id = $1", id, fileName)
	return err
}

// FinishUploadJob records the import job a split upload started.
func (s *Store) FinishUploadJob(ctx context.Context, id string, jobID int64) error {
	_, err := s.Pool.Exec(ctx, "UPDATE uploads SET job_id = $2 WHERE id = $1", id, jobID)
	return err
}

// StaleUploads are the ids of split uploads started before olderThan.
func (s *Store) StaleUploads(ctx context.Context, olderThan time.Time) ([]string, error) {
	rows, err := s.Pool.Query(ctx, "SELECT id::text FROM uploads WHERE created_at < $1", olderThan)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func (s *Store) DeleteUpload(ctx context.Context, id string) error {
	_, err := s.Pool.Exec(ctx, "DELETE FROM uploads WHERE id = $1", id)
	return err
}
