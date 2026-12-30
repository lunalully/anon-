// Package database persists ANON investigations, evidence, correlations,
// module audit records and the HTTP response cache in a local SQLite file.
package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	_ "modernc.org/sqlite" // pure-Go SQLite driver

	"github.com/lunalully/anon-/internal/collectors"
	"github.com/lunalully/anon-/internal/config"
	"github.com/lunalully/anon-/pkg/helpers"
	"github.com/lunalully/anon-/pkg/models"
)

// ErrNotFound is returned when an investigation does not exist.
var ErrNotFound = errors.New("database: investigation not found")

// DB wraps SQLite storage.
type DB struct {
	sql  *sql.DB
	path string
}

var _ collectors.CacheStore = (*DB)(nil)

const schemaV1 = `
CREATE TABLE IF NOT EXISTS investigations (
  id TEXT PRIMARY KEY,
  schema_version TEXT NOT NULL,
  anon_version TEXT NOT NULL,
  kind TEXT NOT NULL,
  query TEXT NOT NULL,
  options_json TEXT NOT NULL,
  targets_json TEXT NOT NULL,
  started_at TEXT NOT NULL,
  completed_at TEXT NOT NULL,
  duration_ms INTEGER NOT NULL,
  errors_json TEXT,
  notes_json TEXT,
  summary_json TEXT NOT NULL,
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_investigations_query ON investigations(query);
CREATE INDEX IF NOT EXISTS idx_investigations_completed ON investigations(completed_at);

CREATE TABLE IF NOT EXISTS evidence (
  investigation_id TEXT NOT NULL REFERENCES investigations(id) ON DELETE CASCADE,
  id TEXT NOT NULL,
  module TEXT NOT NULL,
  source TEXT NOT NULL,
  kind TEXT NOT NULL,
  label TEXT NOT NULL,
  value TEXT NOT NULL,
  url TEXT,
  collected_at TEXT NOT NULL,
  http_status INTEGER,
  snippet TEXT,
  confidence TEXT NOT NULL,
  notes TEXT,
  reasons_json TEXT,
  tags_json TEXT,
  attributes_json TEXT,
  metadata_json TEXT,
  PRIMARY KEY (investigation_id, id)
);
CREATE INDEX IF NOT EXISTS idx_evidence_url ON evidence(url);

CREATE TABLE IF NOT EXISTS relationships (
  investigation_id TEXT NOT NULL REFERENCES investigations(id) ON DELETE CASCADE,
  id TEXT NOT NULL,
  from_type TEXT NOT NULL,
  from_value TEXT NOT NULL,
  from_label TEXT,
  to_type TEXT NOT NULL,
  to_value TEXT NOT NULL,
  to_label TEXT,
  kind TEXT NOT NULL,
  status TEXT NOT NULL,
  confidence TEXT NOT NULL,
  score INTEGER NOT NULL,
  factors_json TEXT NOT NULL,
  evidence_ids_json TEXT,
  limitations_json TEXT,
  PRIMARY KEY (investigation_id, id)
);
CREATE INDEX IF NOT EXISTS idx_relationships_inv ON relationships(investigation_id);

CREATE TABLE IF NOT EXISTS module_runs (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  investigation_id TEXT NOT NULL REFERENCES investigations(id) ON DELETE CASCADE,
  module TEXT NOT NULL,
  target_json TEXT NOT NULL,
  status TEXT NOT NULL,
  started_at TEXT NOT NULL,
  finished_at TEXT NOT NULL,
  duration_ms INTEGER NOT NULL,
  sources_checked INTEGER NOT NULL,
  results INTEGER NOT NULL,
  errors_json TEXT,
  notes_json TEXT,
  sources_json TEXT
);
CREATE INDEX IF NOT EXISTS idx_module_runs_inv ON module_runs(investigation_id);

CREATE TABLE IF NOT EXISTS cache (
  key TEXT PRIMARY KEY,
  payload BLOB NOT NULL,
  expires_at TEXT NOT NULL,
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_cache_expires ON cache(expires_at);
`

// Open opens (and migrates) the SQLite database at path. ":memory:" creates a
// private in-memory database suitable for tests.
func Open(path string) (*DB, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		path = config.Default().Storage.Database
	}
	var dsn string
	if path == ":memory:" {
		dsn = fmt.Sprintf("file:anon-%s?mode=memory&cache=shared&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)", helpers.ShortHash(helpers.NewID("mem"), 10))
	} else {
		abs, err := filepath.Abs(config.ResolvePath(path))
		if err != nil {
			return nil, fmt.Errorf("resolve database path: %w", err)
		}
		if err := os.MkdirAll(filepath.Dir(abs), 0o700); err != nil {
			return nil, fmt.Errorf("create database directory: %w", err)
		}
		path = abs
		uriPath := filepath.ToSlash(abs)
		if runtime.GOOS == "windows" && !strings.HasPrefix(uriPath, "/") {
			uriPath = "/" + uriPath // file:///C:/... URI form
		}
		fileURL := (&url.URL{Scheme: "file", Path: uriPath}).String()
		dsn = fileURL + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)"
	}
	sdb, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	sdb.SetMaxOpenConns(4)
	sdb.SetMaxIdleConns(4)
	db := &DB{sql: sdb, path: path}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := db.migrate(ctx); err != nil {
		sdb.Close()
		return nil, err
	}
	return db, nil
}

// Close closes the underlying database.
func (db *DB) Close() error { return db.sql.Close() }

func (db *DB) migrate(ctx context.Context) error {
	var version int
	if err := db.sql.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	if version == 0 {
		if _, err := db.sql.ExecContext(ctx, schemaV1); err != nil {
			return fmt.Errorf("apply schema v1: %w", err)
		}
		if _, err := db.sql.ExecContext(ctx, "PRAGMA user_version = 1"); err != nil {
			return fmt.Errorf("set schema version: %w", err)
		}
		return nil
	}
	if version > 1 {
		return fmt.Errorf("database schema version %d is newer than this ANON build supports (1)", version)
	}
	return nil
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "null"
	}
	return string(b)
}

func timeString(t time.Time) string {
	if t.IsZero() {
		return time.Now().UTC().Format(time.RFC3339Nano)
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func parseTime(s string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, s)
	return t
}

// SaveInvestigation inserts or replaces an investigation and all children in
// one transaction. It is idempotent for the same investigation ID.
func (db *DB) SaveInvestigation(ctx context.Context, inv *models.Investigation) error {
	if inv == nil || inv.ID == "" {
		return errors.New("save investigation: nil investigation or empty ID")
	}
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	for _, table := range []string{"evidence", "relationships", "module_runs", "investigations"} {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE "+map[string]string{
			"evidence": "investigation_id = ?", "relationships": "investigation_id = ?",
			"module_runs": "investigation_id = ?", "investigations": "id = ?",
		}[table], inv.ID); err != nil {
			return fmt.Errorf("clear existing %s: %w", table, err)
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO investigations
		(id, schema_version, anon_version, kind, query, options_json, targets_json, started_at, completed_at, duration_ms, errors_json, notes_json, summary_json, created_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		inv.ID, inv.SchemaVersion, inv.ANONVersion, inv.Kind, inv.Query, mustJSON(inv.Options), mustJSON(inv.Targets),
		timeString(inv.StartedAt), timeString(inv.CompletedAt), inv.DurationMS, mustJSON(inv.Errors), mustJSON(inv.Notes),
		mustJSON(inv.Summary), timeString(time.Now().UTC()))
	if err != nil {
		return fmt.Errorf("insert investigation: %w", err)
	}
	evStmt, err := tx.PrepareContext(ctx, `INSERT INTO evidence
		(id, investigation_id, module, source, kind, label, value, url, collected_at, http_status, snippet, confidence, notes, reasons_json, tags_json, attributes_json, metadata_json)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer evStmt.Close()
	for _, e := range inv.Evidence {
		if _, err := evStmt.ExecContext(ctx, e.ID, inv.ID, e.Module, e.Source, e.Kind, e.Label, e.Value, e.URL,
			timeString(e.CollectedAt), e.HTTPStatus, e.Snippet, string(e.Confidence), e.Notes,
			mustJSON(e.Reasons), mustJSON(e.Tags), mustJSON(e.Attributes), mustJSON(e.Metadata)); err != nil {
			return fmt.Errorf("insert evidence %s: %w", e.ID, err)
		}
	}
	relStmt, err := tx.PrepareContext(ctx, `INSERT INTO relationships
		(investigation_id, id, from_type, from_value, from_label, to_type, to_value, to_label, kind, status, confidence, score, factors_json, evidence_ids_json, limitations_json)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer relStmt.Close()
	for _, r := range inv.Relationships {
		if _, err := relStmt.ExecContext(ctx, inv.ID, r.ID, r.From.Type, r.From.Value, r.From.Label,
			r.To.Type, r.To.Value, r.To.Label, r.Kind, string(r.Status), string(r.Confidence), r.Score,
			mustJSON(r.Factors), mustJSON(r.EvidenceIDs), mustJSON(r.Limitations)); err != nil {
			return fmt.Errorf("insert relationship %s: %w", r.ID, err)
		}
	}
	runStmt, err := tx.PrepareContext(ctx, `INSERT INTO module_runs
		(investigation_id, module, target_json, status, started_at, finished_at, duration_ms, sources_checked, results, errors_json, notes_json, sources_json)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer runStmt.Close()
	for _, m := range inv.ModuleRuns {
		if _, err := runStmt.ExecContext(ctx, inv.ID, m.Module, mustJSON(m.Target), m.Status,
			timeString(m.StartedAt), timeString(m.FinishedAt), m.DurationMS, m.SourcesChecked, m.Results,
			mustJSON(m.Errors), mustJSON(m.Notes), mustJSON(m.Sources)); err != nil {
			return fmt.Errorf("insert module run: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit investigation: %w", err)
	}
	return nil
}

// GetInvestigation loads a full investigation by ID.
func (db *DB) GetInvestigation(ctx context.Context, id string) (*models.Investigation, error) {
	inv := &models.Investigation{}
	var opts, targets, errs, notes, summary, started, completed string
	err := db.sql.QueryRowContext(ctx, `SELECT schema_version, anon_version, kind, query, options_json, targets_json,
		started_at, completed_at, duration_ms, errors_json, notes_json, summary_json, id
		FROM investigations WHERE id = ?`, id).Scan(
		&inv.SchemaVersion, &inv.ANONVersion, &inv.Kind, &inv.Query, &opts, &targets,
		&started, &completed, &inv.DurationMS, &errs, &notes, &summary, &inv.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	inv.StartedAt, inv.CompletedAt = parseTime(started), parseTime(completed)
	_ = json.Unmarshal([]byte(opts), &inv.Options)
	_ = json.Unmarshal([]byte(targets), &inv.Targets)
	_ = json.Unmarshal([]byte(errs), &inv.Errors)
	_ = json.Unmarshal([]byte(notes), &inv.Notes)
	_ = json.Unmarshal([]byte(summary), &inv.Summary)

	rows, err := db.sql.QueryContext(ctx, `SELECT id, module, source, kind, label, value, url, collected_at, http_status, snippet, confidence, notes, reasons_json, tags_json, attributes_json, metadata_json
		FROM evidence WHERE investigation_id = ? ORDER BY rowid`, id)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		e := models.Evidence{Investigation: id}
		var collected, conf, reasons, tags, attrs, meta string
		if err := rows.Scan(&e.ID, &e.Module, &e.Source, &e.Kind, &e.Label, &e.Value, &e.URL, &collected,
			&e.HTTPStatus, &e.Snippet, &conf, &e.Notes, &reasons, &tags, &attrs, &meta); err != nil {
			rows.Close()
			return nil, err
		}
		e.CollectedAt = parseTime(collected)
		e.Confidence = models.Confidence(conf)
		_ = json.Unmarshal([]byte(reasons), &e.Reasons)
		_ = json.Unmarshal([]byte(tags), &e.Tags)
		_ = json.Unmarshal([]byte(attrs), &e.Attributes)
		_ = json.Unmarshal([]byte(meta), &e.Metadata)
		inv.Evidence = append(inv.Evidence, e)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	rrows, err := db.sql.QueryContext(ctx, `SELECT id, from_type, from_value, from_label, to_type, to_value, to_label, kind, status, confidence, score, factors_json, evidence_ids_json, limitations_json
		FROM relationships WHERE investigation_id = ? ORDER BY rowid`, id)
	if err != nil {
		return nil, err
	}
	for rrows.Next() {
		r := models.Relationship{}
		var status, conf, factors, evIDs, lims string
		if err := rrows.Scan(&r.ID, &r.From.Type, &r.From.Value, &r.From.Label, &r.To.Type, &r.To.Value, &r.To.Label,
			&r.Kind, &status, &conf, &r.Score, &factors, &evIDs, &lims); err != nil {
			rrows.Close()
			return nil, err
		}
		r.Status = models.RelationshipStatus(status)
		r.Confidence = models.Confidence(conf)
		_ = json.Unmarshal([]byte(factors), &r.Factors)
		_ = json.Unmarshal([]byte(evIDs), &r.EvidenceIDs)
		_ = json.Unmarshal([]byte(lims), &r.Limitations)
		inv.Relationships = append(inv.Relationships, r)
	}
	if err := rrows.Err(); err != nil {
		rrows.Close()
		return nil, err
	}
	rrows.Close()

	mrows, err := db.sql.QueryContext(ctx, `SELECT module, target_json, status, started_at, finished_at, duration_ms, sources_checked, results, errors_json, notes_json, sources_json
		FROM module_runs WHERE investigation_id = ? ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	for mrows.Next() {
		m := models.ModuleRun{}
		var target, started, finished, errs, notes, sources string
		if err := mrows.Scan(&m.Module, &target, &m.Status, &started, &finished, &m.DurationMS, &m.SourcesChecked, &m.Results, &errs, &notes, &sources); err != nil {
			mrows.Close()
			return nil, err
		}
		_ = json.Unmarshal([]byte(target), &m.Target)
		m.StartedAt, m.FinishedAt = parseTime(started), parseTime(finished)
		_ = json.Unmarshal([]byte(errs), &m.Errors)
		_ = json.Unmarshal([]byte(notes), &m.Notes)
		_ = json.Unmarshal([]byte(sources), &m.Sources)
		inv.ModuleRuns = append(inv.ModuleRuns, m)
	}
	if err := mrows.Err(); err != nil {
		mrows.Close()
		return nil, err
	}
	mrows.Close()
	return inv, nil
}

// LatestForQuery returns the most recent investigation ID whose query matches
// exactly (case-insensitive). kind may be empty to match any kind.
func (db *DB) LatestForQuery(ctx context.Context, query, kind string) (string, error) {
	var id string
	var err error
	if kind != "" {
		err = db.sql.QueryRowContext(ctx, `SELECT id FROM investigations WHERE lower(query) = lower(?) AND kind = ? ORDER BY completed_at DESC, rowid DESC LIMIT 1`, query, kind).Scan(&id)
	} else {
		err = db.sql.QueryRowContext(ctx, `SELECT id FROM investigations WHERE lower(query) = lower(?) ORDER BY completed_at DESC, rowid DESC LIMIT 1`, query).Scan(&id)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return id, err
}

// FindInvestigationIDsByPrefix returns up to limit investigation IDs whose
// beginning matches prefix. Matching is literal (no SQL wildcard expansion)
// and is intended to resolve truncated IDs copied from a terminal.
func (db *DB) FindInvestigationIDsByPrefix(ctx context.Context, prefix string, limit int) ([]string, error) {
	if limit <= 0 {
		limit = 10
	}
	prefix = strings.ToLower(strings.TrimSpace(prefix))
	if prefix == "" {
		return nil, nil
	}
	rows, err := db.sql.QueryContext(ctx, `SELECT id FROM investigations WHERE substr(id, 1, length(?)) = ? ORDER BY completed_at DESC, rowid DESC LIMIT ?`, prefix, prefix, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// RecentForQuery returns up to limit full investigations for a query ordered
// newest first. When kind is empty, investigations of all kinds are returned.
func (db *DB) RecentForQuery(ctx context.Context, query, kind string, limit int) ([]*models.Investigation, error) {
	if limit <= 0 {
		limit = 2
	}
	rows, err := db.sql.QueryContext(ctx, `SELECT id FROM investigations WHERE lower(query) = lower(?) AND (? = '' OR kind = ?) ORDER BY completed_at DESC, rowid DESC LIMIT ?`, query, kind, kind, limit)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]*models.Investigation, 0, len(ids))
	for _, id := range ids {
		inv, err := db.GetInvestigation(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, inv)
	}
	return out, nil
}

// Get implements collectors.CacheStore.
func (db *DB) Get(ctx context.Context, key string) ([]byte, bool) {
	var payload []byte
	var expires string
	err := db.sql.QueryRowContext(ctx, `SELECT payload, expires_at FROM cache WHERE key = ?`, key).Scan(&payload, &expires)
	if err != nil {
		return nil, false
	}
	if !parseTime(expires).After(time.Now().UTC()) {
		_, _ = db.sql.ExecContext(ctx, `DELETE FROM cache WHERE key = ?`, key)
		return nil, false
	}
	return payload, true
}

// Set implements collectors.CacheStore.
func (db *DB) Set(ctx context.Context, key string, payload []byte, ttl time.Duration) error {
	if ttl <= 0 {
		return nil
	}
	now := time.Now().UTC()
	_, err := db.sql.ExecContext(ctx, `INSERT INTO cache(key, payload, expires_at, created_at) VALUES (?,?,?,?)
		ON CONFLICT(key) DO UPDATE SET payload = excluded.payload, expires_at = excluded.expires_at, created_at = excluded.created_at`,
		key, payload, now.Add(ttl).Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	return err
}

// PruneCache removes expired entries and, when maxEntries > 0, the oldest
// entries beyond that bound.
func (db *DB) PruneCache(ctx context.Context, maxEntries int) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := db.sql.ExecContext(ctx, `DELETE FROM cache WHERE expires_at <= ?`, now); err != nil {
		return err
	}
	if maxEntries > 0 {
		if _, err := db.sql.ExecContext(ctx, `DELETE FROM cache WHERE key NOT IN (SELECT key FROM cache ORDER BY created_at DESC LIMIT ?)`, maxEntries); err != nil {
			return err
		}
	}
	return nil
}
