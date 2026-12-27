package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// TaskRun is one in-process scheduler task's memory (design.md §7 task_runs):
// when it last ran, when it last succeeded, and its last error. It survives a
// reboot so a daily task never skips a day just because the box restarted.
type TaskRun struct {
	Name      string
	LastRunAt *time.Time
	LastOKAt  *time.Time
	LastError string
}

// TaskRun reads one task's saved state. ErrNotFound means it has never run.
func (s *Store) TaskRun(ctx context.Context, name string) (TaskRun, error) {
	var (
		run  = TaskRun{Name: name}
		last sql.NullString
		ok   sql.NullString
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT last_run_at, last_ok_at, last_error FROM task_runs WHERE name = ?`, name).
		Scan(&last, &ok, &run.LastError)
	if errors.Is(err, sql.ErrNoRows) {
		return TaskRun{}, ErrNotFound
	}
	if err != nil {
		return TaskRun{}, fmt.Errorf("reading task run %s: %w", name, err)
	}
	if run.LastRunAt, err = nullableTime(last); err != nil {
		return TaskRun{}, err
	}
	if run.LastOKAt, err = nullableTime(ok); err != nil {
		return TaskRun{}, err
	}
	return run, nil
}

// RecordTaskRun records that a task just ran. A successful run moves
// last_ok_at; a failed one keeps the last success and saves the error. Either
// way last_run_at moves, so the task's cadence is remembered across restarts.
func (s *Store) RecordTaskRun(ctx context.Context, name string, now time.Time, runErr error) error {
	now = now.UTC()
	lastOK := any(nil)
	message := ""
	if runErr == nil {
		lastOK = Stamp(now)
	} else {
		message = runErr.Error()
		if len(message) > 1000 {
			message = message[:1000]
		}
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO task_runs (name, last_run_at, last_ok_at, last_error)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(name) DO UPDATE SET
		  last_run_at = excluded.last_run_at,
		  last_ok_at = CASE WHEN excluded.last_ok_at IS NOT NULL THEN excluded.last_ok_at ELSE task_runs.last_ok_at END,
		  last_error = excluded.last_error`,
		name, Stamp(now), lastOK, message)
	if err != nil {
		return fmt.Errorf("recording task run %s: %w", name, err)
	}
	return nil
}
