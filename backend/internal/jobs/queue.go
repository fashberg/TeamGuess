// Package jobs: simple, robust job queue on Postgres (FOR UPDATE SKIP LOCKED) plus scheduler.
// Multiple worker instances are possible; periodic jobs are created only once via dedupe_key.
package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/teamguess/backend/internal/db"
)

type Handler struct {
	Run    func(ctx context.Context, payload json.RawMessage) error
	GiveUp func(ctx context.Context, payload json.RawMessage, err error) // after max_attempts
}

type Queue struct {
	db       *db.DB
	handlers map[string]Handler

	wg    sync.WaitGroup     // running workers (Shutdown waits for them)
	base  context.Context    // base for running jobs: doesn't end with the server context, only in Shutdown
	abort context.CancelFunc // cancels running jobs (shutdown grace period exceeded)
}

func NewQueue(d *db.DB) *Queue {
	base, abort := context.WithCancel(context.Background())
	return &Queue{db: d, handlers: map[string]Handler{}, base: base, abort: abort}
}

func (q *Queue) Register(kind string, h Handler) { q.handlers[kind] = h }

// Enqueue creates a job. dedupe != "" prevents duplicates (ON CONFLICT DO NOTHING).
func (q *Queue) Enqueue(ctx context.Context, kind string, payload any, dedupe string, runAt time.Time) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	var key *string
	if dedupe != "" {
		key = &dedupe
	}
	if runAt.IsZero() {
		runAt = time.Now()
	}
	_, err = q.db.Sys.Exec(ctx, `INSERT INTO jobs (kind, payload, dedupe_key, run_at) VALUES ($1,$2,$3,$4)
		ON CONFLICT (dedupe_key) DO NOTHING`, kind, b, key, runAt)
	return err
}

type job struct {
	id          int64
	kind        string
	payload     json.RawMessage
	attempts    int
	maxAttempts int
}

func (q *Queue) claim(ctx context.Context) (*job, error) {
	var j job
	err := q.db.Sys.QueryRow(ctx, `UPDATE jobs SET locked_at=now(), attempts=attempts+1
		WHERE id = (SELECT id FROM jobs WHERE done_at IS NULL AND run_at <= now() AND attempts < max_attempts
			AND (locked_at IS NULL OR locked_at < now() - interval '10 minutes')
			ORDER BY run_at FOR UPDATE SKIP LOCKED LIMIT 1)
		RETURNING id, kind, payload, attempts, max_attempts`).Scan(&j.id, &j.kind, &j.payload, &j.attempts, &j.maxAttempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &j, err
}

func (q *Queue) process(ctx context.Context, j *job) {
	h, ok := q.handlers[j.kind]
	var err error
	if !ok {
		err = fmt.Errorf("unbekannter Job-Typ %q", j.kind)
	} else {
		// Running jobs may finish during shutdown (Shutdown only cancels them after the grace period)
		jctx, cancel := context.WithTimeout(q.base, 5*time.Minute)
		func() {
			defer func() {
				if r := recover(); r != nil {
					err = fmt.Errorf("panic: %v", r)
				}
			}()
			err = h.Run(jctx, j.payload)
		}()
		cancel()
	}
	// Write status even after the server context ended – otherwise the job would stay locked for 10 minutes
	ctx, cancelDB := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancelDB()
	if err == nil {
		_, _ = q.db.Sys.Exec(ctx, `UPDATE jobs SET done_at=now(), locked_at=NULL, last_error=NULL WHERE id=$1`, j.id)
		return
	}
	slog.Warn("job failed", "kind", j.kind, "id", j.id, "attempt", j.attempts, "err", err)
	backoff := time.Duration(j.attempts*j.attempts) * 30 * time.Second
	_, _ = q.db.Sys.Exec(ctx, `UPDATE jobs SET locked_at=NULL, last_error=$2, run_at=now()+$3::interval WHERE id=$1`,
		j.id, err.Error(), fmt.Sprintf("%d seconds", int(backoff.Seconds())))
	if j.attempts >= j.maxAttempts && ok && h.GiveUp != nil {
		h.GiveUp(ctx, j.payload, err)
	}
}

// Run starts n workers until ctx ends (after that no new jobs are fetched, see Shutdown).
func (q *Queue) Run(ctx context.Context, workers int) {
	for i := 0; i < workers; i++ {
		q.wg.Add(1)
		go func() {
			defer q.wg.Done()
			for ctx.Err() == nil {
				j, err := q.claim(ctx)
				if err != nil {
					slog.Warn("job claim", "err", err)
				}
				if j == nil {
					select {
					case <-ctx.Done():
						return
					case <-time.After(time.Second):
					}
					continue
				}
				q.process(ctx, j)
			}
		}()
	}
}

// Shutdown waits up to grace for running jobs after the Run context ended, then cancels them.
// Cancelled jobs are rescheduled with backoff (process records the error).
func (q *Queue) Shutdown(grace time.Duration) {
	done := make(chan struct{})
	go func() { q.wg.Wait(); close(done) }()
	select {
	case <-done:
		return
	case <-time.After(grace):
	}
	q.abort()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		slog.Warn("jobs: Worker beim Herunterfahren nicht beendet")
	}
}

// Cleanup deletes finished jobs older than 14 days.
func (q *Queue) Cleanup(ctx context.Context) {
	_, _ = q.db.Sys.Exec(ctx, `DELETE FROM jobs WHERE done_at < now() - interval '14 days'`)
}
