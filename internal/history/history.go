package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

var ErrRunNotFound = errors.New("run not found")

type Assertion struct {
	Position int
	Type     string
	Passed   bool
	Score    *int
}

type Run struct {
	ID         int64
	Name       string
	Model      string
	Passed     bool
	LatencyMS  int64
	CostUSD    *float64
	CreatedAt  time.Time
	Assertions []Assertion
}

type Diff struct {
	Regression     bool
	NewFailures    []string
	ScoreDelta     *float64
	LatencyDeltaMS int64
	CostDeltaUSD   *float64
}

type Store struct{ db *sql.DB }

func Open(path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("database path is required")
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	db.SetMaxOpenConns(1)
	store := &Store{db: db}
	if err := store.initialize(); err != nil {
		db.Close()
		return nil, err
	}
	return store, nil
}

func (store *Store) initialize() error {
	statements := []string{
		"PRAGMA busy_timeout = 5000",
		"PRAGMA journal_mode = WAL",
		`CREATE TABLE IF NOT EXISTS runs (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL, model TEXT NOT NULL, passed INTEGER NOT NULL,
			latency_ms INTEGER NOT NULL CHECK(latency_ms >= 0), cost_usd REAL,
			created_at TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS assertions (
			run_id INTEGER NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
			position INTEGER NOT NULL, type TEXT NOT NULL, passed INTEGER NOT NULL,
			score INTEGER, PRIMARY KEY(run_id, position)
		)`,
	}
	for _, statement := range statements {
		if _, err := store.db.Exec(statement); err != nil {
			return fmt.Errorf("initialize database: %w", err)
		}
	}
	return nil
}

func (store *Store) Close() error { return store.db.Close() }

func validateRun(run Run) error {
	if strings.TrimSpace(run.Name) == "" || strings.TrimSpace(run.Model) == "" {
		return fmt.Errorf("run name and model are required")
	}
	if run.LatencyMS < 0 {
		return fmt.Errorf("latency cannot be negative")
	}
	if run.CostUSD != nil && (*run.CostUSD < 0 || math.IsNaN(*run.CostUSD) || math.IsInf(*run.CostUSD, 0)) {
		return fmt.Errorf("cost must be finite and non-negative")
	}
	for index, assertion := range run.Assertions {
		if assertion.Position != index || strings.TrimSpace(assertion.Type) == "" {
			return fmt.Errorf("assertion %d has invalid position or type", index+1)
		}
		if assertion.Score != nil && (*assertion.Score < 1 || *assertion.Score > 5) {
			return fmt.Errorf("assertion %d score must be between 1 and 5", index+1)
		}
	}
	return nil
}

func (store *Store) Save(ctx context.Context, run Run) (int64, error) {
	if err := validateRun(run); err != nil {
		return 0, err
	}
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin run transaction: %w", err)
	}
	defer tx.Rollback()
	createdAt := time.Now().UTC().Format(time.RFC3339Nano)
	result, err := tx.ExecContext(ctx, `INSERT INTO runs(name, model, passed, latency_ms, cost_usd, created_at) VALUES(?, ?, ?, ?, ?, ?)`, run.Name, run.Model, run.Passed, run.LatencyMS, run.CostUSD, createdAt)
	if err != nil {
		return 0, fmt.Errorf("insert run: %w", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("read run ID: %w", err)
	}
	for _, assertion := range run.Assertions {
		if _, err := tx.ExecContext(ctx, `INSERT INTO assertions(run_id, position, type, passed, score) VALUES(?, ?, ?, ?, ?)`, id, assertion.Position, assertion.Type, assertion.Passed, assertion.Score); err != nil {
			return 0, fmt.Errorf("insert assertion %d: %w", assertion.Position+1, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit run: %w", err)
	}
	return id, nil
}

func (store *Store) Load(ctx context.Context, id int64) (Run, error) {
	if id <= 0 {
		return Run{}, fmt.Errorf("run ID must be positive")
	}
	var run Run
	var cost sql.NullFloat64
	var created string
	err := store.db.QueryRowContext(ctx, `SELECT id, name, model, passed, latency_ms, cost_usd, created_at FROM runs WHERE id = ?`, id).Scan(&run.ID, &run.Name, &run.Model, &run.Passed, &run.LatencyMS, &cost, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return Run{}, fmt.Errorf("%w: %d", ErrRunNotFound, id)
	}
	if err != nil {
		return Run{}, fmt.Errorf("load run: %w", err)
	}
	if cost.Valid {
		run.CostUSD = &cost.Float64
	}
	run.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
	if err != nil {
		return Run{}, fmt.Errorf("parse run timestamp: %w", err)
	}
	rows, err := store.db.QueryContext(ctx, `SELECT position, type, passed, score FROM assertions WHERE run_id = ? ORDER BY position`, id)
	if err != nil {
		return Run{}, fmt.Errorf("load assertions: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var assertion Assertion
		var score sql.NullInt64
		if err := rows.Scan(&assertion.Position, &assertion.Type, &assertion.Passed, &score); err != nil {
			return Run{}, fmt.Errorf("scan assertion: %w", err)
		}
		if score.Valid {
			value := int(score.Int64)
			assertion.Score = &value
		}
		run.Assertions = append(run.Assertions, assertion)
	}
	if err := rows.Err(); err != nil {
		return Run{}, fmt.Errorf("read assertions: %w", err)
	}
	return run, nil
}

func Compare(baseline, current Run) (Diff, error) {
	if baseline.ID <= 0 || current.ID <= 0 || baseline.ID == current.ID {
		return Diff{}, fmt.Errorf("baseline and current must be distinct persisted runs")
	}
	if baseline.Name != current.Name || baseline.Model != current.Model {
		return Diff{}, fmt.Errorf("runs are incompatible: name and model must match")
	}
	diff := Diff{LatencyDeltaMS: current.LatencyMS - baseline.LatencyMS}
	if baseline.CostUSD != nil && current.CostUSD != nil {
		value := *current.CostUSD - *baseline.CostUSD
		diff.CostDeltaUSD = &value
	}
	var baselineScores, currentScores float64
	var scoreCount int
	for index, currentAssertion := range current.Assertions {
		if index < len(baseline.Assertions) {
			baselineAssertion := baseline.Assertions[index]
			if baselineAssertion.Type == currentAssertion.Type && baselineAssertion.Passed && !currentAssertion.Passed {
				diff.NewFailures = append(diff.NewFailures, fmt.Sprintf("%s #%d", currentAssertion.Type, index+1))
			}
			if baselineAssertion.Type == "judge" && currentAssertion.Type == "judge" && baselineAssertion.Score != nil && currentAssertion.Score != nil {
				baselineScores += float64(*baselineAssertion.Score)
				currentScores += float64(*currentAssertion.Score)
				scoreCount++
			}
		} else if !currentAssertion.Passed {
			diff.NewFailures = append(diff.NewFailures, fmt.Sprintf("%s #%d", currentAssertion.Type, index+1))
		}
	}
	if scoreCount > 0 {
		value := (currentScores - baselineScores) / float64(scoreCount)
		diff.ScoreDelta = &value
	}
	diff.Regression = len(diff.NewFailures) > 0 || (diff.ScoreDelta != nil && *diff.ScoreDelta < 0)
	return diff, nil
}
