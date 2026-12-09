// Read-only Postgres adapter: list and get findings for the API, and the seen-check for the worker.
// Parameterised queries only; connects with a SELECT-only role.
// No business rules.

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Stuti-Agarwal/redpanda-kalshi-usecase/internal/market"
)

type Store struct{ pool *pgxpool.Pool }

// Filter narrows List. Empty fields mean "any". Limit must be set by the caller.
type Filter struct {
	Label  market.Label
	Status market.Status
	Limit  int
}

func New(ctx context.Context, dsn string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, errors.New("store: DATABASE_URL does not parse") // the DSN holds a password: never echo it
	}
	cfg.MaxConns = 4
	cfg.ConnConfig.ConnectTimeout = 5 * time.Second
	// A slow query must not hold a connection for ever.
	cfg.ConnConfig.RuntimeParams["statement_timeout"] = "5000"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("store: %w", err)
	}
	return &Store{pool: pool}, nil
}

func (s *Store) Close() { s.pool.Close() }

func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

func (s *Store) List(ctx context.Context, f Filter) ([]market.Finding, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT payload FROM findings
		WHERE ($1 = '' OR label = $1) AND ($2 = '' OR status = $2)
		ORDER BY window_start DESC, finding_id
		LIMIT $3`, string(f.Label), string(f.Status), f.Limit)
	if err != nil {
		return nil, fmt.Errorf("store: list: %w", err)
	}
	defer rows.Close()
	out := []market.Finding{}
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, fmt.Errorf("store: list: %w", err)
		}
		var fd market.Finding
		if err := json.Unmarshal(raw, &fd); err != nil {
			return nil, fmt.Errorf("store: payload: %w", err)
		}
		out = append(out, fd)
	}
	return out, rows.Err()
}

func (s *Store) Get(ctx context.Context, id string) (market.Finding, bool, error) {
	var raw []byte
	var fd market.Finding
	err := s.pool.QueryRow(ctx, `SELECT payload FROM findings WHERE finding_id = $1`, id).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return fd, false, nil
	}
	if err != nil {
		return fd, false, fmt.Errorf("store: get: %w", err)
	}
	if err := json.Unmarshal(raw, &fd); err != nil {
		return fd, false, fmt.Errorf("store: payload: %w", err)
	}
	return fd, true, nil
}

// Seen reports whether this exact input was already explained with this prompt version.
func (s *Store) Seen(ctx context.Context, id, hash, promptVersion string) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM findings WHERE finding_id = $1 AND input_hash = $2 AND prompt_version = $3)`,
		id, hash, promptVersion).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("store: seen: %w", err)
	}
	return ok, nil
}
