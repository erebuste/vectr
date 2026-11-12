package store

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// ZeroFiles are the files recorded as zero bytes.
func (s *Store) ZeroFiles(ctx context.Context) ([]File, error) {
	rows, err := s.Pool.Query(ctx, "SELECT "+fileCols+" FROM files WHERE size = 0 ORDER BY id")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (File, error) { return scanFile(r) })
}

// VisitActionFiles reads bounded batches, releasing the connection before visit
// updates or deletes a row. The initial upper bound prevents concurrent uploads
// from extending an administrative scan indefinitely.
func (s *Store) VisitActionFiles(ctx context.Context, upper int64, visit func(File) error) error {
	var last int64
	for last < upper {
		rows, err := s.Pool.Query(ctx, `SELECT `+fileCols+` FROM files WHERE id>$1 AND id<=$2 ORDER BY id LIMIT 256`, last, upper)
		if err != nil {
			return err
		}
		batch, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (File, error) { return scanFile(r) })
		if err != nil {
			return err
		}
		if len(batch) == 0 {
			break
		}
		for _, f := range batch {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := visit(f); err != nil {
				return err
			}
			last = f.ID
		}
	}
	return nil
}

func (s *Store) ActionFileUpperBound(ctx context.Context) (int64, error) {
	var upper int64
	err := s.Pool.QueryRow(ctx, `SELECT COALESCE(max(id),0) FROM files`).Scan(&upper)
	return upper, err
}

func (s *Store) SetFileSize(ctx context.Context, id, size int64) error {
	_, err := s.Pool.Exec(ctx, `UPDATE files SET size=$2 WHERE id=$1`, id, size)
	return err
}

func (s *Store) AdminJobs(ctx context.Context) ([]Job, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+jobCols+` FROM jobs WHERE user_id IS NULL ORDER BY id DESC LIMIT 100`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Job, error) { return scanJob(r) })
}
