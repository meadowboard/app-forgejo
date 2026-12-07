package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/meadowboard/app-forgejo/internal/forgejo"
)

var _ forgejo.Reasons = (*Store)(nil)

// NotPlanned implements forgejo.Reasons.
func (s *Store) NotPlanned(ctx context.Context, issueKey string) (time.Time, bool, error) {
	var at time.Time
	err := s.pool.QueryRow(ctx, "SELECT closed_at FROM not_planned_issues WHERE issue_key = $1", issueKey).Scan(&at)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, false, nil
	}
	return at, err == nil, err
}

// SetNotPlanned implements forgejo.Reasons.
func (s *Store) SetNotPlanned(ctx context.Context, issueKey string, closedAt time.Time) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO not_planned_issues (issue_key, closed_at) VALUES ($1, $2)
		ON CONFLICT (issue_key) DO UPDATE SET closed_at = EXCLUDED.closed_at`, issueKey, closedAt)
	return err
}

// ClearNotPlanned implements forgejo.Reasons.
func (s *Store) ClearNotPlanned(ctx context.Context, issueKey string) error {
	_, err := s.pool.Exec(ctx, "DELETE FROM not_planned_issues WHERE issue_key = $1", issueKey)
	return err
}
