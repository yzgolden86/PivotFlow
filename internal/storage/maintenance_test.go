package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"github.com/yzgolden86/PivotFlow/internal/site/credential"
)

func TestOfflineSQLiteReadOnlyDoesNotCreateOrMigrate(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "missing.db")
	if db, err := OpenOfflineSQLite(ctx, path, true); err == nil {
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		t.Fatal("missing target accepted")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("missing target created: %v", err)
	}
	seed, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seed.Exec("CREATE TABLE legacy_marker(id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	if err := seed.Close(); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(path)
	db, err := OpenOfflineSQLite(ctx, path, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyOfflineSQLite(ctx, db); err == nil {
		t.Fatal("incompatible schema passed")
	}
	if _, err := db.Exec("CREATE TABLE forbidden(id INTEGER)"); err == nil {
		t.Fatal("read-only connection allowed writes")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Fatal("read-only validation changed source")
	}
}

func TestOfflineCredentialsAuthenticatesWrongKeyWithoutCreatingKey(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "primary.db")
	store, err := CreateSQLiteStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := OpenOfflineSQLite(ctx, path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	key := bytes.Repeat([]byte{9}, 32)
	cipher, _ := credential.New(key, "v1")
	sealed, _ := cipher.Seal("private-test-value")
	if _, err := db.Exec("INSERT INTO channels(name,url,oauth_credential,created_at,updated_at) VALUES('offline','https://invalid.example',?,1,1)", sealed); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FUSION_MASTER_KEY_FILE", "")
	t.Setenv("FUSION_MASTER_KEY_VERSION", "v1")
	t.Setenv("FUSION_MASTER_KEY", "")
	if err := VerifyOfflineCredentials(ctx, db, path); err == nil {
		t.Fatal("encrypted DB without key passed")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), "fusion-master.key")); !os.IsNotExist(err) {
		t.Fatal("validation generated a key")
	}
	t.Setenv("FUSION_MASTER_KEY", base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	if err := VerifyOfflineCredentials(ctx, db, path); err == nil {
		t.Fatal("wrong key passed")
	}
	t.Setenv("FUSION_MASTER_KEY", base64.RawURLEncoding.EncodeToString(key))
	if err := VerifyOfflineCredentials(ctx, db, path); err != nil {
		t.Fatalf("correct key failed: %v", err)
	}
}
