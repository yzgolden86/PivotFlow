package outcome

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/yzgolden86/PivotFlow/internal/model"
	_ "modernc.org/sqlite"
)

const maxPendingLimit = 1000

// Journal is a strictly synchronous, independent queue of known site results.
// Acknowledged IDs retain a small hash tombstone so conflicting reuse is rejected.
type Journal struct {
	db   *sql.DB
	path string
}

func Open(path string) (*Journal, error) {
	absolute, err := validateJournalPath(path)
	if err != nil {
		return nil, err
	}
	if err := prepareJournalParent(absolute); err != nil {
		return nil, err
	}
	if err := prepareJournalFile(absolute); err != nil {
		return nil, err
	}
	// Inspect ownership before enabling WAL: an accidental primary DB path
	// must not have its journal mode changed by the sidecar constructor.
	dsn := strings.Split(journalDSN(absolute), "?")[0] + "?_pragma=busy_timeout(3000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	j := &Journal{db: db, path: absolute}
	if err := j.initialize(context.Background()); err != nil {
		_ = db.Close()
		return nil, err
	}
	return j, nil
}

func (j *Journal) initialize(ctx context.Context) error {
	var foreign int
	if err := j.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' AND name NOT IN ('site_outcome_events','journal_health')`).Scan(&foreign); err != nil {
		return err
	}
	if foreign != 0 {
		return errors.New("site outcome journal path belongs to another database")
	}
	var mode string
	if err := j.db.QueryRowContext(ctx, `PRAGMA journal_mode=WAL`).Scan(&mode); err != nil {
		return err
	}
	if !strings.EqualFold(mode, "wal") {
		return errors.New("site outcome journal requires WAL")
	}
	if _, err := j.db.ExecContext(ctx, `PRAGMA synchronous=FULL`); err != nil {
		return err
	}
	var syncMode int
	if err := j.db.QueryRowContext(ctx, `PRAGMA synchronous`).Scan(&syncMode); err != nil {
		return err
	}
	if syncMode != 2 {
		return errors.New("site outcome journal requires FULL sync")
	}
	_, err := j.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS site_outcome_events (
        id TEXT PRIMARY KEY NOT NULL, occurred_at INTEGER NOT NULL, event_hash TEXT NOT NULL,
        event_json BLOB, acknowledged INTEGER NOT NULL DEFAULT 0 CHECK(acknowledged IN (0,1)));
        CREATE INDEX IF NOT EXISTS site_outcome_pending ON site_outcome_events(acknowledged,occurred_at,id);
        CREATE TABLE IF NOT EXISTS journal_health(singleton INTEGER PRIMARY KEY CHECK(singleton=1),nonce INTEGER NOT NULL);
        INSERT INTO journal_health(singleton,nonce) VALUES(1,0) ON CONFLICT(singleton) DO NOTHING;`)
	if err != nil {
		return err
	}
	return tightenJournalPermissions(j.path)
}

func (j *Journal) Append(ctx context.Context, e model.SiteOutcome) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	payload, hash, err := e.Payload()
	if err != nil {
		return err
	}
	tx, err := j.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(ctx, `INSERT INTO site_outcome_events(id,occurred_at,event_hash,event_json) VALUES(?,?,?,?) ON CONFLICT(id) DO NOTHING`, e.ID, e.OccurredAt, hash, payload)
	if err != nil {
		return err
	}
	var storedHash string
	if err := tx.QueryRowContext(ctx, `SELECT event_hash FROM site_outcome_events WHERE id=?`, e.ID).Scan(&storedHash); err != nil {
		return err
	}
	if hash != storedHash {
		return model.ErrSiteOutcomeConflict
	}
	return tx.Commit()
}

func (j *Journal) Pending(ctx context.Context, limit int) ([]model.SiteOutcome, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		return nil, errors.New("pending limit must be positive")
	}
	if limit > maxPendingLimit {
		limit = maxPendingLimit
	}
	rows, err := j.db.QueryContext(ctx, `SELECT id,occurred_at,event_hash,event_json FROM site_outcome_events WHERE acknowledged=0 ORDER BY occurred_at,id LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	events := make([]model.SiteOutcome, 0, limit)
	for rows.Next() {
		var id, hash string
		var at int64
		var payload []byte
		if err := rows.Scan(&id, &at, &hash, &payload); err != nil {
			return nil, err
		}
		var event model.SiteOutcome
		decoder := json.NewDecoder(bytes.NewReader(payload))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&event); err != nil {
			return nil, fmt.Errorf("damaged site outcome: %w", err)
		}
		canonical, actual, err := event.Payload()
		if err != nil || event.ID != id || event.OccurredAt != at || hash != actual || !bytes.Equal(canonical, payload) {
			return nil, errors.New("damaged site outcome identity or hash")
		}
		events = append(events, event)
	}
	return events, rows.Err()
}

// Ack verifies the same payload identity before clearing its recoverable bytes.
func (j *Journal) Ack(ctx context.Context, e model.SiteOutcome) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	_, hash, err := e.Payload()
	if err != nil {
		return err
	}
	result, err := j.db.ExecContext(ctx, `UPDATE site_outcome_events SET acknowledged=1,event_json=NULL WHERE id=? AND event_hash=?`, e.ID, hash)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows > 0 {
		return nil
	}
	var existing string
	err = j.db.QueryRowContext(ctx, `SELECT event_hash FROM site_outcome_events WHERE id=?`, e.ID).Scan(&existing)
	if errors.Is(err, sql.ErrNoRows) {
		return errors.New("cannot acknowledge an unrecorded site outcome")
	}
	if err != nil {
		return err
	}
	return model.ErrSiteOutcomeConflict
}

func (j *Journal) Count(ctx context.Context) (int64, error) {
	var count int64
	err := j.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM site_outcome_events WHERE acknowledged=0`).Scan(&count)
	return count, err
}

// Check commits a bounded write; a readable but unwritable journal is unhealthy.
func (j *Journal) Check(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	result, err := j.db.ExecContext(ctx, `UPDATE journal_health SET nonce=nonce+1 WHERE singleton=1`)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err == nil && rows != 1 {
		return errors.New("site outcome journal health row missing")
	}
	return err
}

func (j *Journal) Close() error {
	if j == nil || j.db == nil {
		return nil
	}
	return j.db.Close()
}

func validateJournalPath(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("open journal database: path must not be empty")
	}
	if strings.EqualFold(path, ":memory:") || strings.HasPrefix(strings.ToLower(path), "file:") {
		return "", errors.New("open journal database: path must be a durable filesystem path, not a SQLite URI")
	}
	if strings.ContainsRune(path, '\x00') {
		return "", errors.New("open journal database: path contains a NUL byte")
	}

	absolutePath, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("open journal database: resolve path: %w", err)
	}
	return filepath.Clean(absolutePath), nil
}

func prepareJournalParent(path string) error {
	parent := filepath.Dir(path)
	info, err := os.Stat(parent)
	if err == nil {
		if !info.IsDir() {
			return fmt.Errorf("parent %q is not a directory", parent)
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	var missing []string
	for dir := parent; ; dir = filepath.Dir(dir) {
		info, statErr := os.Stat(dir)
		if statErr == nil {
			if !info.IsDir() {
				return fmt.Errorf("parent %q is not a directory", dir)
			}
			break
		}
		if !errors.Is(statErr, os.ErrNotExist) {
			return statErr
		}
		missing = append(missing, dir)

		next := filepath.Dir(dir)
		if next == dir {
			return fmt.Errorf("no existing ancestor for journal parent %q", parent)
		}
	}

	for i := len(missing) - 1; i >= 0; i-- {
		dir := missing[i]
		if err := os.Mkdir(dir, 0o700); err != nil {
			if errors.Is(err, os.ErrExist) {
				continue
			}
			return fmt.Errorf("create journal parent %q: %w", dir, err)
		}
		if err := os.Chmod(dir, 0o700); err != nil {
			return fmt.Errorf("set permissions on new journal parent %q: %w", dir, err)
		}
	}
	return nil
}

func prepareJournalFile(path string) error {
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err == nil {
		chmodErr := file.Chmod(0o600)
		closeErr := file.Close()
		if chmodErr != nil {
			_ = os.Remove(path)
			return fmt.Errorf("set permissions on new journal file %q: %w", path, chmodErr)
		}
		if closeErr != nil {
			_ = os.Remove(path)
			return fmt.Errorf("close new journal file %q: %w", path, closeErr)
		}
		return nil
	}
	if !errors.Is(err, os.ErrExist) {
		return fmt.Errorf("create journal file %q: %w", path, err)
	}

	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("stat journal file %q: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("journal path %q is not a regular file", path)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("set permissions on journal file %q: %w", path, err)
	}
	return nil
}

func tightenJournalPermissions(path string) error {
	for _, candidate := range []string{path, path + "-wal", path + "-shm", path + "-journal"} {
		if err := os.Chmod(candidate, 0o600); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return fmt.Errorf("set permissions on %q: %w", candidate, err)
		}
	}
	return nil
}

func journalDSN(path string) string {
	slashPath := filepath.ToSlash(path)
	if filepath.VolumeName(path) != "" && !strings.HasPrefix(slashPath, "/") {
		slashPath = "/" + slashPath
	}
	databaseURL := url.URL{Scheme: "file", Path: slashPath}

	query := url.Values{}
	query.Add("_pragma", "busy_timeout(3000)")
	query.Add("_pragma", "journal_mode(WAL)")
	query.Add("_pragma", "synchronous(FULL)")
	query.Add("_pragma", "wal_autocheckpoint(1000)")
	return databaseURL.String() + "?" + query.Encode()
}
