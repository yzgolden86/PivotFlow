package storage

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
)

func TestR05LegacyWebSessionSchemaMigratesWithoutDeletingTokenOwners(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy-sessions.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE web_sessions(token_hash VARCHAR(64) PRIMARY KEY,role VARCHAR(16) NOT NULL,auth_token_id BIGINT NOT NULL DEFAULT 0,expires_at BIGINT NOT NULL,created_at BIGINT NOT NULL)`)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		token, role string
		owner       int64
	}{{"legacy-admin", "admin", 0}, {"legacy-self", "api_token", 42}} {
		if _, err = db.Exec(`INSERT INTO web_sessions VALUES(?,?,?,?,?)`, model.HashToken(row.token), row.role, row.owner, time.Now().Add(time.Hour).UnixMilli(), time.Now().UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		store, err := CreateSQLiteStore(path)
		if err != nil {
			t.Fatal(err)
		}
		loaded, err := store.LoadWebSessions(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(loaded) != 2 {
			t.Fatalf("migration deleted existing session rows: count=%d", len(loaded))
		}
		if old := loaded[model.HashToken("legacy-admin")]; old.AdminGeneration != "" {
			t.Fatal("legacy admin was silently granted current generation")
		}
		if self := loaded[model.HashToken("legacy-self")]; self.Role != model.WebRoleAPIToken || self.AuthTokenID != 42 {
			t.Fatal("legacy Token session identity changed")
		}
		_ = store.Close()
	}
}
