package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type Job struct {
	ID         int64           `json:"id"`
	UserID     *int64          `json:"userId"`
	Kind       string          `json:"kind"`
	State      string          `json:"state"`
	Params     json.RawMessage `json:"params"`
	Result     json.RawMessage `json:"result"`
	Error      *string         `json:"error"`
	File       *string         `json:"file"`
	Size       *int64          `json:"size"`
	CreatedAt  time.Time       `json:"createdAt"`
	FinishedAt *time.Time      `json:"finishedAt"`
}

const jobCols = `id, user_id, kind, state, params, result, error, file, size, created_at, finished_at`

func scanJob(row pgx.Row) (Job, error) {
	var j Job
	err := row.Scan(&j.ID, &j.UserID, &j.Kind, &j.State, &j.Params, &j.Result, &j.Error, &j.File, &j.Size, &j.CreatedAt, &j.FinishedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	return j, err
}

func (s *Store) CreateJob(ctx context.Context, kind string, userID *int64, params json.RawMessage, now time.Time) (Job, error) {
	return insertJob(ctx, s.Pool, kind, userID, params, now)
}

func insertJob(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, kind string, userID *int64, params json.RawMessage, now time.Time) (Job, error) {
	j, err := scanJob(q.QueryRow(ctx, `INSERT INTO jobs (kind,user_id,state,params,created_at)
		VALUES ($1,$2,'queued',$3,$4) RETURNING `+jobCols, kind, userID, params, now))
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return Job{}, ErrTaken
	}
	return j, err
}

// CreateUploadJob creates a job for split upload id and records it on the upload in one
// transaction, so neither exists without the other. If the upload already has a job, that job is
// returned with fresh false and nothing is created.
func (s *Store) CreateUploadJob(ctx context.Context, id, kind string, userID *int64, params json.RawMessage,
	now time.Time) (j Job, fresh bool, err error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return Job{}, false, err
	}
	defer tx.Rollback(ctx)
	var existing *int64
	if err := tx.QueryRow(ctx, `SELECT job_id FROM uploads WHERE id=$1 FOR UPDATE`, id).Scan(&existing); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			err = ErrNotFound
		}
		return Job{}, false, err
	}
	if existing != nil {
		j, err = scanJob(tx.QueryRow(ctx, `SELECT `+jobCols+` FROM jobs WHERE id=$1`, *existing))
		return j, false, err
	}
	if j, err = insertJob(ctx, tx, kind, userID, params, now); err != nil {
		return Job{}, false, err
	}
	if _, err := tx.Exec(ctx, `UPDATE uploads SET job_id=$2 WHERE id=$1`, id, j.ID); err != nil {
		return Job{}, false, err
	}
	return j, true, tx.Commit(ctx)
}

func (s *Store) JobByID(ctx context.Context, id int64) (Job, error) {
	return scanJob(s.Pool.QueryRow(ctx, `SELECT `+jobCols+` FROM jobs WHERE id=$1`, id))
}

func (s *Store) UserJobs(ctx context.Context, userID int64, kind string) ([]Job, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+jobCols+` FROM jobs WHERE user_id=$1 AND kind=$2 ORDER BY id DESC`, userID, kind)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Job, error) { return scanJob(r) })
}

// ImportJobs are the latest 100 import jobs of every user and the server.
func (s *Store) ImportJobs(ctx context.Context) ([]Job, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+jobCols+` FROM jobs
		WHERE kind IN ('import-vectr','import-zipline') ORDER BY id DESC LIMIT 100`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Job, error) { return scanJob(r) })
}

// ImportWaiting reports whether a queued or running import-vectr job reads split upload id's zip.
func (s *Store) ImportWaiting(ctx context.Context, id string) (bool, error) {
	var ok bool
	err := s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM jobs WHERE kind='import-vectr'
		AND state IN ('queued','running') AND params->>'upload'=$1)`, id).Scan(&ok)
	return ok, err
}

func (s *Store) RunJob(ctx context.Context, id int64) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE jobs SET state='running' WHERE id=$1 AND state='queued'`, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (s *Store) FinishJob(ctx context.Context, id int64, result json.RawMessage, file *string, size *int64, reason *string, now time.Time) error {
	state := "done"
	if reason != nil {
		state = "failed"
	}
	_, err := s.Pool.Exec(ctx, `UPDATE jobs SET state=$2,result=$3,file=$4,size=$5,error=$6,finished_at=$7
		WHERE id=$1 AND state IN ('queued','running')`, id, state, result, file, size, reason, now)
	return err
}

// FailStaleJobs is called once at process start, before accepting any new jobs.
func (s *Store) FailStaleJobs(ctx context.Context, now time.Time) error {
	_, err := s.Pool.Exec(ctx, `UPDATE jobs SET state='failed', error='The server stopped before this job finished.', finished_at=$1
		WHERE state IN ('queued','running')`, now)
	return err
}

func (s *Store) ExpiredExports(ctx context.Context, before time.Time) ([]Job, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+jobCols+` FROM jobs
		WHERE kind='export' AND state IN ('done','failed') AND finished_at < $1 ORDER BY id`, before)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Job, error) { return scanJob(r) })
}

func (s *Store) DeleteFinishedJob(ctx context.Context, id int64) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM jobs WHERE id=$1 AND state IN ('done','failed')`, id)
	return err
}
