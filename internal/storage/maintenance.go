package storage

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/yzgolden86/PivotFlow/internal/site/credential"
	"github.com/yzgolden86/PivotFlow/internal/storage/schema"
	sqlstore "github.com/yzgolden86/PivotFlow/internal/storage/sql"
)

func ValidateOfflineSQLiteEnvironment() error {
	for _, name := range []string{"PIVOTFLOW_MYSQL", "PIVOTFLOW_POSTGRES"} {
		if strings.TrimSpace(os.Getenv(name)) != "" {
			return fmt.Errorf("offline maintenance supports local SQLite only; unset %s before opening any database", name)
		}
	}
	if value := strings.TrimSpace(os.Getenv("PIVOTFLOW_ENABLE_SQLITE_REPLICA")); value != "" && value != "0" {
		return errors.New("offline maintenance does not support Hybrid; unset PIVOTFLOW_ENABLE_SQLITE_REPLICA before opening any database")
	}
	return nil
}

func ValidateOfflineSQLitePath(path string) error {
	if strings.TrimSpace(path) == "" || path == ":memory:" || strings.HasPrefix(strings.ToLower(path), "file:") || strings.Contains(path, "://") {
		return errors.New("offline SQLite requires an existing regular filesystem file, not a URI or memory database")
	}
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("inspect existing offline SQLite file: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return errors.New("offline SQLite target must be a non-empty regular file")
	}
	return nil
}

func OpenOfflineSQLite(ctx context.Context, path string, readOnly bool) (*sql.DB, error) {
	if err := ValidateOfflineSQLitePath(path); err != nil {
		return nil, err
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	mode := "rw"
	if readOnly {
		mode = "ro"
	}
	query := url.Values{"mode": {mode}, "_pragma": {"busy_timeout(3000)", "foreign_keys(1)"}}
	if readOnly {
		query.Add("_pragma", "query_only(1)")
	}
	uriPath := filepath.ToSlash(absolute)
	if !strings.HasPrefix(uriPath, "/") {
		uriPath = "/" + uriPath
	}
	dsn := (&url.URL{Scheme: "file", Path: uriPath, RawQuery: query.Encode()}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func VerifyOfflineIntegrity(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, "PRAGMA integrity_check")
	if err != nil {
		return errors.New("SQLite integrity check could not run")
	}
	valid := false
	for rows.Next() {
		var result string
		if err := rows.Scan(&result); err != nil || result != "ok" {
			_ = rows.Close()
			return errors.New("SQLite integrity check failed")
		}
		valid = true
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil || !valid {
		return errors.New("SQLite integrity check did not complete")
	}
	foreign, err := db.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return errors.New("SQLite foreign key check could not run")
	}
	defer func() { _ = foreign.Close() }()
	if foreign.Next() {
		return errors.New("SQLite foreign key check failed")
	}
	return foreign.Err()
}

func VerifyOfflineSQLite(ctx context.Context, db *sql.DB) error {
	if err := VerifyOfflineIntegrity(ctx, db); err != nil {
		return err
	}
	definitions := []func() *schema.TableBuilder{
		schema.DefineSchemaMigrationsTable, schema.DefineChannelsTable, schema.DefineAPIKeysTable,
		schema.DefineChannelModelsTable, schema.DefineChannelModelCooldownsTable, schema.DefineChannelCostEventsTable,
		schema.DefineChannelURLStatesTable, schema.DefineAuthTokensTable, schema.DefineTokenSettlementsTable,
		schema.DefineSystemAccessTokensTable, schema.DefineSystemSettingsTable, schema.DefineWebSessionsTable,
		schema.DefineAdminSessionStateTable, schema.DefineSitesTable, schema.DefineSiteAccountsTable,
		schema.DefineSiteAccountModelsTable, schema.DefineSiteAccountBalanceSnapshotsTable,
		schema.DefineSiteAccountDailyBalancesTable, schema.DefineSiteAnnouncementsTable,
		schema.DefineCheckinRunsTable, schema.DefineCheckinAttemptsTable, schema.DefineSiteChannelBindingsTable,
		schema.DefineSiteTasksTable, schema.DefineSiteTaskLeasesTable, schema.DefineSiteOutcomeReceiptsTable,
		schema.DefineSiteOutcomeTargetTombstonesTable,
		schema.DefineSiteAccountNativeQuotasTable, schema.DefineSiteCheckinDecisionsTable,
		schema.DefineSiteCredentialExchangesTable, schema.DefineChannelCredentialExchangesTable,
		schema.DefineWebhookEndpointsTable, schema.DefineWebhookEventStatesTable, schema.DefineBackupSettingsTable,
		schema.DefineLogsTable, schema.DefineRequestTracesTable, schema.DefineDebugLogsTable,
		schema.DefineHybridReplicationOutboxTable, schema.DefineHybridReplicationCursorsTable,
		schema.DefineHybridReplicationReceiptsTable, schema.DefineHybridChannelTombstonesTable,
		schema.DefineModelFingerprintsTable, schema.DefineFingerprintTestResultsTable, schema.DefineSiteAccountBalanceSamplesTable,
	}
	reference, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return err
	}
	defer func() { _ = reference.Close() }()
	reference.SetMaxOpenConns(1)
	for _, define := range definitions {
		table := define()
		if _, err := reference.ExecContext(ctx, table.BuildSQLite()); err != nil {
			return fmt.Errorf("build schema reference for %s: %w", table.Name(), err)
		}
		expected, err := offlineColumns(ctx, reference, table.Name())
		if err != nil {
			return err
		}
		actual, err := offlineColumns(ctx, db, table.Name())
		if err != nil {
			return err
		}
		if len(actual) == 0 {
			return fmt.Errorf("incompatible schema: missing table %s; run --migrate-only on an offline copy", table.Name())
		}
		for column, expectedType := range expected {
			actualType, exists := actual[column]
			if !exists || !strings.EqualFold(expectedType, actualType) {
				return fmt.Errorf("incompatible schema: %s.%s is missing or has an incompatible type; run --migrate-only on an offline copy", table.Name(), column)
			}
		}
	}
	return nil
}

func offlineColumns(ctx context.Context, db *sql.DB, table string) (map[string]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT name,type FROM pragma_table_info(?)`, table)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	columns := make(map[string]string)
	for rows.Next() {
		var name, kind string
		if err := rows.Scan(&name, &kind); err != nil {
			return nil, err
		}
		columns[name] = kind
	}
	return columns, rows.Err()
}

func LoadOfflineCredentialCipher(primaryPath string) (*credential.Cipher, error) {
	raw := strings.TrimSpace(os.Getenv("FUSION_MASTER_KEY"))
	if raw == "" {
		keyPath := strings.TrimSpace(os.Getenv("FUSION_MASTER_KEY_FILE"))
		if keyPath == "" {
			keyPath = filepath.Join(filepath.Dir(primaryPath), "fusion-master.key")
		}
		payload, err := os.ReadFile(keyPath)
		if err != nil {
			return nil, fmt.Errorf("read existing offline credential key (never generated): %w", err)
		}
		raw = strings.TrimSpace(string(payload))
	}
	for _, decoder := range []*base64.Encoding{base64.RawURLEncoding, base64.URLEncoding, base64.RawStdEncoding, base64.StdEncoding} {
		key, err := decoder.DecodeString(raw)
		if err == nil && len(key) == 32 {
			return credential.New(key, os.Getenv("FUSION_MASTER_KEY_VERSION"))
		}
	}
	return nil, credential.ErrInvalidMasterKey
}

func VerifyOfflineCredentials(ctx context.Context, db *sql.DB, primaryPath string) error {
	var cipher *credential.Cipher
	if strings.TrimSpace(os.Getenv("FUSION_MASTER_KEY")) != "" || strings.TrimSpace(os.Getenv("FUSION_MASTER_KEY_FILE")) != "" {
		var err error
		cipher, err = LoadOfflineCredentialCipher(primaryPath)
		if err != nil {
			return err
		}
	}
	rows, err := db.QueryContext(ctx, `SELECT m.name,p.name FROM sqlite_master m JOIN pragma_table_info(m.name) p WHERE m.type='table' AND (p.name LIKE '%ciphertext' OR (m.name='channels' AND p.name='oauth_credential') OR (m.name='api_keys' AND p.name='api_key'))`)
	if err != nil {
		return err
	}
	type secretColumn struct{ table, column string }
	var columns []secretColumn
	for rows.Next() {
		var column secretColumn
		if err := rows.Scan(&column.table, &column.column); err != nil {
			_ = rows.Close()
			return err
		}
		columns = append(columns, column)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return err
	}
	quote := func(identifier string) string { return `"` + strings.ReplaceAll(identifier, `"`, `""`) + `"` }
	for _, column := range columns {
		values, err := db.QueryContext(ctx, "SELECT "+quote(column.column)+" FROM "+quote(column.table)+" WHERE "+quote(column.column)+" IS NOT NULL AND "+quote(column.column)+"<>''")
		if err != nil {
			return err
		}
		for values.Next() {
			var value string
			if err := values.Scan(&value); err != nil {
				_ = values.Close()
				return err
			}
			if !strings.HasSuffix(column.column, "ciphertext") && !strings.HasPrefix(value, "fc1.") {
				continue
			}
			if cipher == nil {
				cipher, err = LoadOfflineCredentialCipher(primaryPath)
				if err != nil {
					_ = values.Close()
					return err
				}
			}
			var decoded json.RawMessage
			if err := cipher.Open(value, &decoded); err != nil {
				_ = values.Close()
				return fmt.Errorf("credential authentication failed for %s.%s (key/version/ciphertext)", column.table, column.column)
			}
		}
		err = values.Err()
		_ = values.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func MigrateOfflineSQLite(ctx context.Context, db *sql.DB, primaryPath string) error {
	if err := migrateSQLite(ctx, db); err != nil {
		return errors.New("SQLite schema migration failed; pre-migration snapshots retained; inspect the isolated schema before resuming")
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM api_keys WHERE api_key<>'') + (SELECT count(*) FROM channels WHERE COALESCE(oauth_credential,'')<>'')`).Scan(&count); err != nil {
		return err
	}
	if count != 0 {
		cipher, err := LoadOfflineCredentialCipher(primaryPath)
		if err != nil {
			return err
		}
		if err := sqlstore.NewSQLStore(db, "sqlite").ConfigureCredentialCipher(ctx, cipher); err != nil {
			return errors.New("offline channel credential migration failed; check the existing credential key")
		}
	}
	return VerifyOfflineSQLite(ctx, db)
}

func SnapshotOfflineSQLite(ctx context.Context, source, destination string) error {
	if _, err := os.Lstat(destination); !errors.Is(err, os.ErrNotExist) {
		return errors.New("snapshot destination must not exist")
	}
	db, err := OpenOfflineSQLite(ctx, source, false)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", destination); err != nil {
		return errors.New("SQLite consistent snapshot failed; any partial destination retained for diagnosis")
	}
	if err := os.Chmod(destination, 0o600); err != nil {
		return err
	}
	clone, err := OpenOfflineSQLite(ctx, destination, true)
	if err != nil {
		return err
	}
	defer func() { _ = clone.Close() }()
	return VerifyOfflineIntegrity(ctx, clone)
}
