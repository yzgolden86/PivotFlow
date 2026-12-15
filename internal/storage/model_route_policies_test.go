//go:build sonic

package storage

import (
	"context"
	"testing"

	"github.com/yzgolden86/PivotFlow/internal/model"
)

func TestModelRoutePoliciesDefaultSettingMigratesLegacyDatabase(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	if err := migrate(ctx, db, DialectSQLite); err != nil {
		t.Fatalf("migrate empty legacy database: %v", err)
	}

	var value, valueType, defaultValue string
	if err := db.QueryRowContext(ctx, `
		SELECT value, value_type, default_value
		FROM system_settings WHERE key = ?
	`, model.ModelRoutePoliciesSettingKey).Scan(&value, &valueType, &defaultValue); err != nil {
		t.Fatalf("read default model route policies: %v", err)
	}
	if value != "[]" || valueType != "json" || defaultValue != "[]" {
		t.Fatalf("default setting=(%q, %q, %q), want (\"[]\", \"json\", \"[]\")", value, valueType, defaultValue)
	}

	const saved = `[{"model":"gpt-5.4","mode":"enabled","preset":"manual","min_samples":20,"hysteresis_percent":10,"weights":[{"channel_id":1,"multiplier":20}]}]`
	if _, err := db.ExecContext(ctx, `UPDATE system_settings SET value = ? WHERE key = ?`, saved, model.ModelRoutePoliciesSettingKey); err != nil {
		t.Fatalf("write saved route policy: %v", err)
	}
	if err := migrate(ctx, db, DialectSQLite); err != nil {
		t.Fatalf("second migration: %v", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT value FROM system_settings WHERE key = ?`, model.ModelRoutePoliciesSettingKey).Scan(&value); err != nil {
		t.Fatalf("read saved route policy: %v", err)
	}
	if value != saved {
		t.Fatalf("migration overwrote saved policy: %q", value)
	}
}
