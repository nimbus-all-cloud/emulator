package conformance

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/nimbus-all-cloud/emulator/pkg/db"
)

const maxHistoryLimit = 100

var scoreIDPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

var (
	ErrInvalidCursor = errors.New("invalid history cursor")
	ErrInvalidLimit  = errors.New("invalid history limit")
)

type cursor struct {
	GeneratedAt string
	ID          string
}

func Migrations() []db.Migration {
	return []db.Migration{{
		Name: "conformance/001_public_scores",
		SQL: `
CREATE TABLE IF NOT EXISTS conformance_public_scores (
  id TEXT PRIMARY KEY,
  suite TEXT NOT NULL,
  version TEXT NOT NULL,
  generated_at TEXT NOT NULL,
  services INTEGER NOT NULL,
  operations INTEGER NOT NULL,
  passed INTEGER NOT NULL,
  failed INTEGER NOT NULL,
  skipped INTEGER NOT NULL,
  score REAL NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_conformance_public_scores_history
  ON conformance_public_scores(generated_at DESC, id DESC);`,
	}}
}

func (s *Service) ingest(ctx context.Context, score PublicScore) error {
	_, err := s.store.DB().ExecContext(ctx, s.store.Rebind(`INSERT INTO conformance_public_scores
		(id,suite,version,generated_at,services,operations,passed,failed,skipped,score)
		VALUES (?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING`),
		score.ID, score.Suite, score.Version, score.GeneratedAt, score.Services,
		score.Operations, score.Passed, score.Failed, score.Skipped, score.Score)
	return err
}

const scoreColumns = `id,suite,version,generated_at,services,operations,passed,failed,skipped,score`

func scanScore(row interface{ Scan(...any) error }) (PublicScore, error) {
	var score PublicScore
	err := row.Scan(&score.ID, &score.Suite, &score.Version, &score.GeneratedAt,
		&score.Services, &score.Operations, &score.Passed, &score.Failed, &score.Skipped, &score.Score)
	return score, err
}

func (s *Service) Latest(ctx context.Context) (*PublicScore, error) {
	score, err := scanScore(s.store.DB().QueryRowContext(ctx,
		`SELECT `+scoreColumns+` FROM conformance_public_scores ORDER BY generated_at DESC, id DESC LIMIT 1`))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &score, nil
}

func (s *Service) History(ctx context.Context, rawCursor string, limit int) ([]PublicScore, *string, error) {
	if limit < 1 || limit > maxHistoryLimit {
		return nil, nil, fmt.Errorf("%w: must be between 1 and %d", ErrInvalidLimit, maxHistoryLimit)
	}
	query := `SELECT ` + scoreColumns + ` FROM conformance_public_scores`
	args := []any{}
	if rawCursor != "" {
		position, err := decodeCursor(rawCursor)
		if err != nil {
			return nil, nil, err
		}
		query += ` WHERE generated_at < ? OR (generated_at = ? AND id < ?)`
		args = append(args, position.GeneratedAt, position.GeneratedAt, position.ID)
	}
	query += ` ORDER BY generated_at DESC, id DESC LIMIT ?`
	args = append(args, limit+1)
	rows, err := s.store.DB().QueryContext(ctx, s.store.Rebind(query), args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	items := make([]PublicScore, 0, limit)
	for rows.Next() {
		score, err := scanScore(rows)
		if err != nil {
			return nil, nil, err
		}
		items = append(items, score)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	var next *string
	if len(items) > limit {
		last := items[limit-1]
		encoded := encodeCursor(cursor{GeneratedAt: last.GeneratedAt, ID: last.ID})
		next = &encoded
		items = items[:limit]
	}
	return items, next, nil
}

func encodeCursor(position cursor) string {
	return base64.RawURLEncoding.EncodeToString([]byte(position.GeneratedAt + "\n" + position.ID))
}

func decodeCursor(raw string) (cursor, error) {
	if len(raw) > 256 || strings.ContainsAny(raw, "\r\n") {
		return cursor{}, ErrInvalidCursor
	}
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return cursor{}, ErrInvalidCursor
	}
	parts := strings.Split(string(decoded), "\n")
	if len(parts) != 2 || !scoreIDPattern.MatchString(parts[1]) {
		return cursor{}, ErrInvalidCursor
	}
	generatedAt, err := time.Parse(time.RFC3339Nano, parts[0])
	if err != nil || generatedAt.UTC().Format(timestampLayout) != parts[0] {
		return cursor{}, ErrInvalidCursor
	}
	return cursor{GeneratedAt: parts[0], ID: parts[1]}, nil
}
