package storage

import (
	"context"
	"errors"
	"testing"

	"github.com/yzgolden86/PivotFlow/internal/model"
	sqlstore "github.com/yzgolden86/PivotFlow/internal/storage/sql"
)

type l01NativeQuotaReader interface {
	GetSiteAccountNativeQuota(context.Context, int64) (*model.SiteAccountNativeQuota, error)
}

func l01NativeQuotaRead(t *testing.T, store any, accountID int64) *model.SiteAccountNativeQuota {
	t.Helper()
	reader, ok := store.(l01NativeQuotaReader)
	if !ok {
		t.Fatal("native quota primary read contract missing")
	}
	record, err := reader.GetSiteAccountNativeQuota(context.Background(), accountID)
	if err != nil {
		t.Fatal(err)
	}
	return record
}

func l01NativeQuotaFact(quantity int64) *model.SiteNativeQuota {
	return &model.SiteNativeQuota{Quantity: quantity, Unit: "quota", Source: "api_user_self.quota", Protocol: "newapi_self_quota_v1"}
}

func TestL01NativeQuotaWritesShareTheOutcomeTransaction(t *testing.T) {
	for _, testCase := range []struct{ name, trigger string }{
		{"native_insert", `CREATE TRIGGER fail_native BEFORE INSERT ON site_account_native_quotas BEGIN SELECT RAISE(ABORT,'native insert failure'); END`},
		{"native_update", `CREATE TRIGGER fail_native BEFORE UPDATE ON site_account_native_quotas BEGIN SELECT RAISE(ABORT,'native update failure'); END`},
		{"account", `CREATE TRIGGER fail_native BEFORE UPDATE ON site_accounts BEGIN SELECT RAISE(ABORT,'account failure'); END`},
		{"task", `CREATE TRIGGER fail_native BEFORE UPDATE ON site_tasks BEGIN SELECT RAISE(ABORT,'task failure'); END`},
		{"receipt", `CREATE TRIGGER fail_native BEFORE INSERT ON site_outcome_receipts BEGIN SELECT RAISE(ABORT,'receipt failure'); END`},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			store, api, event, _ := siteOutcomeFixture(t)
			event.NativeQuota = l01NativeQuotaFact(0)
			if got := l01NativeQuotaRead(t, store, event.SiteAccountID); got != nil {
				t.Fatalf("new account invented native fact: %+v", got)
			}
			ctx := context.Background()
			db := store.(outcomeSQL)
			if _, err := db.ExecContext(ctx, testCase.trigger); err != nil {
				t.Fatal(err)
			}
			if err := api.ApplySiteOutcome(ctx, event); err == nil {
				t.Fatal("partial outcome reported success")
			}
			if got := l01NativeQuotaRead(t, store, event.SiteAccountID); got != nil {
				t.Fatalf("native fact escaped rollback: %+v", got)
			}
			account, err := store.GetSiteAccount(ctx, event.SiteAccountID)
			if err != nil || account.Balance != nil {
				t.Fatalf("partial balance: %+v %v", account, err)
			}
			task, err := store.GetSiteTask(ctx, event.Task.ID)
			if err != nil || task.Status != "running" {
				t.Fatalf("partial terminal task: %+v %v", task, err)
			}
			receipt, err := api.GetSiteOutcomeReceipt(ctx, event.ID)
			if err != nil || receipt != nil {
				t.Fatalf("partial receipt: %+v %v", receipt, err)
			}
			if _, err := db.ExecContext(ctx, `DROP TRIGGER fail_native`); err != nil {
				t.Fatal(err)
			}
			if err := api.ApplySiteOutcome(ctx, event); err != nil {
				t.Fatal(err)
			}
			got := l01NativeQuotaRead(t, store, event.SiteAccountID)
			if got == nil || got.Fact == nil || got.Fact.Quantity != 0 || got.ObservedAt != 2000 || got.CheckedAt != 2000 {
				t.Fatalf("explicit zero lost after local retry: %+v", got)
			}
		})
	}
}

func TestL01NativeQuotaWatermarksPreserveKnownFactsAcrossFailureAndReopen(t *testing.T) {
	store, api, event, path := siteOutcomeFixture(t)
	ctx := context.Background()
	event.Task = nil
	event.NativeQuota = l01NativeQuotaFact(1234567)
	if err := api.ApplySiteOutcome(ctx, event); err != nil {
		t.Fatal(err)
	}
	failed := model.SiteOutcome{ID: "refresh:failed", Kind: "refresh", SiteID: event.SiteID, SiteAccountID: event.SiteAccountID, OccurredAt: 4000, LocalDay: event.LocalDay, Refresh: &model.SiteOutcomeRefresh{Status: "failed", AccountStatus: "error", Error: "request_failed"}}
	if err := api.ApplySiteOutcome(ctx, failed); err != nil {
		t.Fatal(err)
	}
	got := l01NativeQuotaRead(t, store, event.SiteAccountID)
	if got == nil || got.Fact == nil || got.Fact.Quantity != 1234567 || got.ObservedAt != 2000 || got.CheckedAt != 4000 {
		t.Fatalf("failed refresh erased or revalidated known fact: %+v", got)
	}
	late := event
	late.ID, late.OccurredAt, late.NativeQuota = "balance:late", 3000, l01NativeQuotaFact(-37)
	if err := api.ApplySiteOutcome(ctx, late); err != nil {
		t.Fatal(err)
	}
	got = l01NativeQuotaRead(t, store, event.SiteAccountID)
	if got.Fact.Quantity != -37 || got.ObservedAt != 3000 || got.CheckedAt != 4000 {
		t.Fatalf("late valid fact lost independent failure watermark: %+v", got)
	}
	missing := event
	missing.ID, missing.OccurredAt, missing.NativeQuota = "balance:missing", 5000, nil
	if err := api.ApplySiteOutcome(ctx, missing); err != nil {
		t.Fatal(err)
	}
	older := event
	older.ID, older.OccurredAt, older.NativeQuota = "balance:older", 1000, l01NativeQuotaFact(999)
	if err := api.ApplySiteOutcome(ctx, older); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := CreateSQLiteStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	got = l01NativeQuotaRead(t, reopened, event.SiteAccountID)
	if got.Fact.Quantity != -37 || got.ObservedAt != 3000 || got.CheckedAt != 5000 {
		t.Fatalf("reopen regressed or invented fresh fact: %+v", got)
	}
	if err := reopened.ApplySiteOutcome(ctx, late); err != nil {
		t.Fatalf("duplicate after reopen: %v", err)
	}
	conflict := late
	conflict.NativeQuota = l01NativeQuotaFact(38)
	if err := reopened.ApplySiteOutcome(ctx, conflict); !errors.Is(err, model.ErrSiteOutcomeConflict) {
		t.Fatalf("changed native fact reused receipt identity: %v", err)
	}
	newer := event
	newer.ID, newer.OccurredAt, newer.NativeQuota = "balance:new", 6000, l01NativeQuotaFact(0)
	if err := reopened.ApplySiteOutcome(ctx, newer); err != nil {
		t.Fatal(err)
	}
	got = l01NativeQuotaRead(t, reopened, event.SiteAccountID)
	if got.Fact.Quantity != 0 || got.ObservedAt != 6000 || got.CheckedAt != 6000 {
		t.Fatalf("new observation failed to restore current zero: %+v", got)
	}
	account, err := reopened.GetSiteAccount(ctx, event.SiteAccountID)
	if err != nil || account.Label != "keep my label" || !account.Enabled || account.AutoRefresh || account.CredentialCiphertext != "synthetic-encrypted" {
		t.Fatalf("native observation changed management intent: %+v %v", account, err)
	}
}

func TestL01NativeQuotaHybridReadsAuthoritativePrimary(t *testing.T) {
	store, api, event, _ := siteOutcomeFixture(t)
	event.NativeQuota = l01NativeQuotaFact(17)
	if err := api.ApplySiteOutcome(context.Background(), event); err != nil {
		t.Fatal(err)
	}
	replica := createTestSQLiteStore(t)
	defer func() { _ = replica.Close() }()
	hybrid := NewHybridStore(replica, store.(*sqlstore.SQLStore))
	defer func() { _ = hybrid.Close() }()
	got := l01NativeQuotaRead(t, hybrid, event.SiteAccountID)
	if got == nil || got.Fact == nil || got.Fact.Quantity != 17 || got.ObservedAt != 2000 {
		t.Fatalf("hybrid did not read primary native fact: %+v", got)
	}
}

func TestL01NativeQuotaMigrationAddsNoInventedLegacyFact(t *testing.T) {
	store, _, event, path := siteOutcomeFixture(t)
	if _, err := store.(outcomeSQL).ExecContext(context.Background(), `DROP TABLE site_account_native_quotas`); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := CreateSQLiteStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	if got := l01NativeQuotaRead(t, reopened, event.SiteAccountID); got != nil {
		t.Fatalf("migration invented native quota from legacy balance: %+v", got)
	}
	if err := reopened.ApplySiteOutcome(context.Background(), event); err != nil {
		t.Fatal(err)
	}
	got := l01NativeQuotaRead(t, reopened, event.SiteAccountID)
	if got == nil || got.Fact != nil || got.ObservedAt != 0 || got.CheckedAt != 2000 {
		t.Fatalf("old event invented raw zero: %+v", got)
	}
}
