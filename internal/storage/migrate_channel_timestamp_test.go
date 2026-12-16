//go:build sonic

package storage

import (
	"context"
	"testing"

	"github.com/yzgolden86/PivotFlow/internal/model"
	sqlstore "github.com/yzgolden86/PivotFlow/internal/storage/sql"
)

func TestMigrate_SQLite_RepairsLegacyMillisecondChannelTimestamps(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	if err := migrate(ctx, db, DialectSQLite); err != nil {
		t.Fatalf("initial migrate: %v", err)
	}
	store := sqlstore.NewSQLStore(db, "sqlite")
	channel, err := store.CreateConfig(ctx, &model.Config{
		Name:         "legacy-millisecond-timestamps",
		URLs:         model.ChannelURLs{{URL: "https://legacy-ms.example.com"}},
		Priority:     1,
		Enabled:      true,
		ModelEntries: []model.ModelEntry{{Model: "gpt-4"}},
	})
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	if err := store.CreateAPIKeysBatch(ctx, []*model.APIKey{{
		ChannelID:   channel.ID,
		KeyIndex:    0,
		APIKey:      "sk-legacy-millisecond-timestamp",
		KeyStrategy: model.KeyStrategySequential,
	}}); err != nil {
		t.Fatalf("create api key: %v", err)
	}
	normal, err := store.CreateConfig(ctx, &model.Config{
		Name:         "normal-second-timestamps",
		URLs:         model.ChannelURLs{{URL: "https://normal-seconds.example.com"}},
		Priority:     1,
		Enabled:      true,
		ModelEntries: []model.ModelEntry{{Model: "gpt-4"}},
	})
	if err != nil {
		t.Fatalf("create normal channel: %v", err)
	}

	const (
		createdMs  = int64(1797315798000)
		updatedMs  = int64(1797315800000)
		normalFrom = int64(1797315701)
		normalTo   = int64(1797315702)
	)
	if _, err := db.ExecContext(ctx, "UPDATE channels SET created_at=?, updated_at=? WHERE id=?", createdMs, updatedMs, channel.ID); err != nil {
		t.Fatalf("seed legacy channel timestamps: %v", err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE api_keys SET created_at=?, updated_at=? WHERE channel_id=?", createdMs, updatedMs, channel.ID); err != nil {
		t.Fatalf("seed legacy api_key timestamps: %v", err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE channels SET created_at=?, updated_at=? WHERE id=?", normalFrom, normalTo, normal.ID); err != nil {
		t.Fatalf("seed normal channel timestamps: %v", err)
	}
	if _, err := db.ExecContext(ctx, "DELETE FROM schema_migrations WHERE version=?", channelTimestampSecondsMigrationVersion); err != nil {
		t.Fatalf("reset timestamp repair migration: %v", err)
	}

	if err := migrate(ctx, db, DialectSQLite); err != nil {
		t.Fatalf("repair migrate: %v", err)
	}
	assertTableTimestamps := func(table, where string, arg int64, wantCreated, wantUpdated int64) {
		t.Helper()
		var createdAt, updatedAt int64
		if err := db.QueryRowContext(ctx, "SELECT created_at, updated_at FROM "+table+" WHERE "+where, arg).Scan(&createdAt, &updatedAt); err != nil {
			t.Fatalf("read %s timestamps: %v", table, err)
		}
		if createdAt != wantCreated || updatedAt != wantUpdated {
			t.Fatalf("%s timestamps=(%d,%d), want (%d,%d)", table, createdAt, updatedAt, wantCreated, wantUpdated)
		}
	}
	assertTableTimestamps("channels", "id=?", channel.ID, createdMs/1000, updatedMs/1000)
	assertTableTimestamps("api_keys", "channel_id=?", channel.ID, createdMs/1000, updatedMs/1000)
	assertTableTimestamps("channels", "id=?", normal.ID, normalFrom, normalTo)

	if err := migrate(ctx, db, DialectSQLite); err != nil {
		t.Fatalf("second migrate must be idempotent: %v", err)
	}
	assertTableTimestamps("channels", "id=?", channel.ID, createdMs/1000, updatedMs/1000)
	assertTableTimestamps("api_keys", "channel_id=?", channel.ID, createdMs/1000, updatedMs/1000)
	assertTableTimestamps("channels", "id=?", normal.ID, normalFrom, normalTo)
}
