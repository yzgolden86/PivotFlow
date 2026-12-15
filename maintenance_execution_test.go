package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/accounting"
	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/site/outcome"
	"github.com/yzgolden86/PivotFlow/internal/storage"
)

func TestMaintenanceRejectsAmbiguousAndUnrelatedArguments(t *testing.T) {
	for _, args := range [][]string{
		{"--check", "--check"},
		{"--check", "--migrate-only"},
		{"--check", "--billing-batch", "1"},
		{"--check", "--recovery-set", "set.json"},
		{"--migrate-only", "--billing-batch=1", "--billing-batch=2"},
		{"--restore-verify", "--recovery-set=a", "--recovery-set=b"},
		{"--restore-verify", "--recovery-set=a", "--snapshot-dir=unused"},
		{"--migrate-only", "--sqlite-path=a", "--sqlite-path=b"},
	} {
		if _, err := parseMaintenanceCommand(args); err == nil {
			t.Errorf("accepted ambiguous/unrelated arguments: %v", args)
		}
	}
	if _, err := parseMaintenanceCommand([]string{"--check", "--snapshot-dir=isolated-set"}); err != nil {
		t.Fatalf("explicit check recovery capture rejected: %v", err)
	}
}

func TestMaintenanceOfflineExecutionMigratesAndCapturesRecoverySet(t *testing.T) {
	for _, name := range []string{"PIVOTFLOW_MYSQL", "PIVOTFLOW_POSTGRES", "PIVOTFLOW_ENABLE_SQLITE_REPLICA", "FUSION_MASTER_KEY_FILE", "PIVOTFLOW_BILLING_JOURNAL_PATH", "PIVOTFLOW_SITE_OUTCOME_JOURNAL_PATH"} {
		t.Setenv(name, "")
	}
	t.Setenv("FUSION_MASTER_KEY", base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{5}, 32)))
	t.Setenv("FUSION_MASTER_KEY_VERSION", "v1")
	dir := t.TempDir()
	path := filepath.Join(dir, "offline.db")
	t.Setenv("SQLITE_PATH", path)
	store, err := storage.CreateSQLiteStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateAuthToken(context.Background(), &model.AuthToken{Token: "offline-cli", Description: "isolated", CreatedAt: time.Now(), IsActive: true}); err != nil {
		t.Fatal(err)
	}
	cipher, err := storage.LoadOfflineCredentialCipher(path)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := cipher.Seal(map[string]string{"token": "isolated"})
	if err != nil {
		t.Fatal(err)
	}
	site, err := store.CreateSite(context.Background(), &model.Site{Name: "offline-cli", Platform: "new-api-family", BaseURL: "https://invalid.example", Timezone: "UTC", TagsJSON: "[]"})
	if err != nil {
		t.Fatal(err)
	}
	account, err := store.CreateSiteAccount(context.Background(), &model.SiteAccount{SiteID: site.ID, Label: "offline", CredentialType: "access_token", CredentialCiphertext: sealed, CredentialKeyVersion: "v1", Status: "healthy", BalanceCurrency: "USD"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	journal, err := accounting.Open(filepath.Join(dir, "billing-pending.db"))
	if err != nil {
		t.Fatal(err)
	}
	for index := 1; index <= 2; index++ {
		if err := journal.Append(context.Background(), model.TokenSettlement{ID: fmt.Sprintf("cli-%d", index), TokenHash: "offline-cli", OccurredAt: int64(index), EffectiveCostUSD: 0.1}); err != nil {
			t.Fatal(err)
		}
	}
	if err := journal.Close(); err != nil {
		t.Fatal(err)
	}
	outcomes, err := outcome.Open(filepath.Join(dir, "site-outcomes.db"))
	if err != nil {
		t.Fatal(err)
	}
	for index := 1; index <= 2; index++ {
		balance := float64(index)
		if err := outcomes.Append(context.Background(), model.SiteOutcome{ID: fmt.Sprintf("cli-outcome-%d", index), Kind: "balance", SiteID: site.ID, SiteAccountID: account.ID, OccurredAt: int64(index), LocalDay: "2026-12-14", Balance: &balance, Currency: "USD"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := outcomes.Close(); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (int, string) {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		if binary := os.Getenv("PIVOTFLOW_MAINTENANCE_BINARY"); binary != "" {
			command := exec.CommandContext(ctx, binary, args...)
			command.Dir = t.TempDir()
			output, err := command.CombinedOutput()
			if err != nil {
				return 1, string(output)
			}
			return 0, string(output)
		}
		flags, err := parseMaintenanceCommand(args)
		if err != nil {
			t.Fatal(err)
		}
		var output bytes.Buffer
		code := runMaintenanceCommand(ctx, flags, &output)
		return code, output.String()
	}
	for iteration := 0; iteration < 2; iteration++ {
		code, output := run("--migrate-only", "--billing-batch", "1")
		if code != 0 || !strings.Contains(output, fmt.Sprintf(`"billing_pending":%d`, 1-iteration)) || !strings.Contains(output, `"billing_processed":1`) || !strings.Contains(output, fmt.Sprintf(`"outcome_pending":%d`, 1-iteration)) || !strings.Contains(output, `"outcome_processed":1`) {
			t.Fatalf("bounded CLI run failed code=%d output=%s", code, output)
		}
	}
	destination := filepath.Join(dir, "recovery")
	code, output := run("--check", "--snapshot-dir", destination)
	if code != 0 || !strings.Contains(output, `"verified":true`) {
		t.Fatalf("offline capture command failed code=%d output=%s", code, output)
	}
	manifest := filepath.Join(destination, "recovery-set.json")
	if payload, err := os.ReadFile(manifest); err != nil || !json.Valid(payload) {
		t.Fatalf("missing real capture manifest: %v", err)
	}
	if code, output := run("--restore-verify", "--recovery-set", manifest); code != 0 || !strings.Contains(output, `"verified":true`) {
		t.Fatalf("real recovery verification failed code=%d output=%s", code, output)
	}
	if code, _ := run("--check", "--snapshot-dir", destination); code == 0 {
		t.Fatal("capture overwrote an existing destination")
	}
}

func TestMaintenanceCheckPlanNeverMigrates(t *testing.T) {
	if buildMaintenancePlan(maintenanceFlags{Mode: maintenanceCheck}).RunMigrations {
		t.Fatal("read-only check plans migrations")
	}
}

func TestMaintenanceOfflineCLIHelper(t *testing.T) {
	if os.Getenv("PIVOTFLOW_OFFLINE_CLI_TEST") != "1" {
		return
	}
	os.Args = append([]string{os.Args[0]}, strings.Split(os.Getenv("PIVOTFLOW_OFFLINE_CLI_ARGS"), "\n")...)
	main()
}

func TestMaintenanceOfflineCLIExistingAndMissingDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "isolated.db")
	store, err := storage.CreateSQLiteStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	run := func(path string) ([]byte, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		binary := os.Getenv("PIVOTFLOW_MAINTENANCE_BINARY")
		var command *exec.Cmd
		if binary != "" {
			command = exec.CommandContext(ctx, binary, "--check")
		} else {
			command = exec.CommandContext(ctx, os.Args[0], "-test.run=^TestMaintenanceOfflineCLIHelper$")
		}
		command.Dir = t.TempDir()
		command.Env = append(os.Environ(), "PIVOTFLOW_OFFLINE_CLI_TEST=1", "PIVOTFLOW_OFFLINE_CLI_ARGS=--check", "SQLITE_PATH="+path, "PIVOTFLOW_MYSQL=", "PIVOTFLOW_POSTGRES=", "PIVOTFLOW_ENABLE_SQLITE_REPLICA=", "PIVOTFLOW_BILLING_JOURNAL_PATH=", "PIVOTFLOW_SITE_OUTCOME_JOURNAL_PATH=", "FUSION_MASTER_KEY=", "FUSION_MASTER_KEY_FILE=", "BIND_ADDRESS=127.0.0.1:0")
		return command.CombinedOutput()
	}
	output, err := run(path)
	if err != nil {
		t.Fatalf("existing isolated DB check failed: %v output=%s", err, output)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("check changed database: %v", err)
	}
	missing := filepath.Join(t.TempDir(), "missing.db")
	if output, err := run(missing); err == nil {
		t.Fatalf("missing DB check succeeded: %s", output)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("check created a missing target: %v", err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var result string
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&result); err != nil || result != "ok" {
		t.Fatalf("DB no longer intact: %q %v", result, err)
	}
}
