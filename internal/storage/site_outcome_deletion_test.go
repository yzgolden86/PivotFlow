package storage

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/yzgolden86/PivotFlow/internal/model"
)

func TestF04SoftDeletedOutcomeCommitsOnlyIdempotentReceipt(t *testing.T) {
	for _, target := range []string{"account", "site"} {
		for _, kind := range []string{"balance", "checkin", "sample", "refresh"} {
			t.Run(target+"/"+kind, func(t *testing.T) {
				store, api, event, path := siteOutcomeFixture(t)
				if kind == "checkin" {
					store, api, event = checkinOutcomeFixture(t)
					path = ""
				}
				ctx := context.Background()
				db := store.(outcomeSQL)
				switch kind {
				case "sample":
					event.Kind = "sample"
					event.Sample = &model.SiteOutcomeSample{ScheduledAt: 1000, Status: "success"}
				case "refresh":
					event.Kind = "refresh"
					event.Refresh = &model.SiteOutcomeRefresh{Status: "success", AccountStatus: "healthy"}
				}
				query, targetID := `UPDATE site_accounts SET deleted_at=3000 WHERE id=?`, event.SiteAccountID
				if target == "site" {
					query, targetID = `UPDATE sites SET deleted_at=3000 WHERE id=?`, event.SiteID
				}
				if _, err := db.ExecContext(ctx, query, targetID); err != nil {
					t.Fatal(err)
				}
				for _, table := range []string{"site_accounts", "site_tasks", "checkin_attempts", "checkin_runs"} {
					if _, err := db.ExecContext(ctx, "CREATE TRIGGER reject_deleted_"+table+" BEFORE UPDATE ON "+table+" BEGIN SELECT RAISE(ABORT,'deleted target must not change'); END"); err != nil {
						t.Fatal(err)
					}
				}
				if err := api.ApplySiteOutcome(ctx, event); err != nil {
					t.Fatalf("deleted target must terminalize with an audit receipt: %v", err)
				}
				if err := api.ApplySiteOutcome(ctx, event); err != nil {
					t.Fatalf("duplicate deleted outcome: %v", err)
				}
				_, hash, err := event.Payload()
				if err != nil {
					t.Fatal(err)
				}
				receipt, err := api.GetSiteOutcomeReceipt(ctx, event.ID)
				if err != nil || receipt == nil || receipt.Hash != hash || receipt.AppliedAt <= 0 {
					t.Fatalf("missing deletion audit receipt: %+v %v", receipt, err)
				}
				var count int
				if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM site_account_balance_snapshots WHERE site_account_id=?`, event.SiteAccountID).Scan(&count); err != nil || count != 0 {
					t.Fatalf("deleted outcome recreated observations: %d %v", count, err)
				}
				if path != "" {
					if err := store.Close(); err != nil {
						t.Fatal(err)
					}
					reopened, err := CreateSQLiteStore(path)
					if err != nil {
						t.Fatal(err)
					}
					defer func() { _ = reopened.Close() }()
					api = reopened
				}
				if err := api.ApplySiteOutcome(ctx, event); err != nil {
					t.Fatalf("receipt must remain idempotent after restart: %v", err)
				}
				conflict := event
				conflict.OccurredAt++
				if err := api.ApplySiteOutcome(ctx, conflict); !errors.Is(err, model.ErrSiteOutcomeConflict) {
					t.Fatalf("conflicting deleted event must remain rejected: %v", err)
				}
			})
		}
	}
}

func TestF04UnknownOrMismatchedOutcomeDoesNotCommitReceipt(t *testing.T) {
	for _, target := range []string{"unknown account", "unknown site", "wrong site", "unknown account on deleted site", "wrong site for deleted account"} {
		t.Run(target, func(t *testing.T) {
			store, api, event, _ := siteOutcomeFixture(t)
			ctx := context.Background()
			db := store.(outcomeSQL)
			switch target {
			case "unknown account":
				event.SiteAccountID = 999999
			case "unknown site":
				event.SiteID = 999999
			case "unknown account on deleted site":
				if _, err := db.ExecContext(ctx, `UPDATE sites SET deleted_at=3000 WHERE id=?`, event.SiteID); err != nil {
					t.Fatal(err)
				}
				event.SiteAccountID = 999999
			default:
				other, err := store.CreateSite(ctx, &model.Site{Name: "other-site", BaseURL: "https://other.invalid", Enabled: true, TagsJSON: "[]"})
				if err != nil {
					t.Fatal(err)
				}
				event.SiteID = other.ID
				if target == "wrong site for deleted account" {
					if _, err := db.ExecContext(ctx, `UPDATE site_accounts SET deleted_at=3000 WHERE id=?`, event.SiteAccountID); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := api.ApplySiteOutcome(ctx, event); err == nil {
				t.Fatal("unknown or mismatched target silently acknowledged")
			}
			if receipt, err := api.GetSiteOutcomeReceipt(ctx, event.ID); err != nil || receipt != nil {
				t.Fatalf("invalid target left a terminal receipt: %+v %v", receipt, err)
			}
		})
	}
}

func TestF04DeletedOutcomeReceiptSQLFailureRemainsRetryable(t *testing.T) {
	store, api, event, _ := siteOutcomeFixture(t)
	ctx := context.Background()
	db := store.(outcomeSQL)
	if _, err := db.ExecContext(ctx, `UPDATE site_accounts SET deleted_at=3000 WHERE id=?`, event.SiteAccountID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `CREATE TRIGGER fail_deleted_receipt BEFORE INSERT ON site_outcome_receipts BEGIN SELECT RAISE(ABORT,'receipt storage unavailable'); END`); err != nil {
		t.Fatal(err)
	}
	if err := api.ApplySiteOutcome(ctx, event); err == nil || !strings.Contains(err.Error(), "receipt storage unavailable") {
		t.Fatalf("ordinary SQL failure must be returned: %v", err)
	}
	if receipt, err := api.GetSiteOutcomeReceipt(ctx, event.ID); err != nil || receipt != nil {
		t.Fatalf("failed receipt committed: %+v %v", receipt, err)
	}
	if _, err := db.ExecContext(ctx, `DROP TRIGGER fail_deleted_receipt`); err != nil {
		t.Fatal(err)
	}
	if err := api.ApplySiteOutcome(ctx, event); err != nil {
		t.Fatalf("deleted outcome did not recover after SQL repair: %v", err)
	}
}

func TestF04TargetLookupSQLFailureDoesNotBecomeDeletedReceipt(t *testing.T) {
	store, api, event, _ := siteOutcomeFixture(t)
	ctx := context.Background()
	db := store.(outcomeSQL)
	if _, err := db.ExecContext(ctx, `ALTER TABLE site_accounts RENAME TO unavailable_site_accounts`); err != nil {
		t.Fatal(err)
	}
	if err := api.ApplySiteOutcome(ctx, event); err == nil || !strings.Contains(err.Error(), "site_accounts") {
		t.Fatalf("target lookup SQL failure must remain explicit: %v", err)
	}
	if receipt, err := api.GetSiteOutcomeReceipt(ctx, event.ID); err != nil || receipt != nil {
		t.Fatalf("failed lookup committed a receipt: %+v %v", receipt, err)
	}
	if _, err := db.ExecContext(ctx, `ALTER TABLE unavailable_site_accounts RENAME TO site_accounts`); err != nil {
		t.Fatal(err)
	}
	if err := api.ApplySiteOutcome(ctx, event); err != nil {
		t.Fatalf("result did not recover after target lookup repair: %v", err)
	}
	account, err := store.GetSiteAccount(ctx, event.SiteAccountID)
	if err != nil || account.Balance == nil || *account.Balance != 77.25 {
		t.Fatalf("ordinary SQL failure lost the known balance: %+v %v", account, err)
	}
}

func TestF04HardDeletedOutcomeCommitsOnlyReceiptAcrossPrimaryRestart(t *testing.T) {
	for _, target := range []string{"account", "site"} {
		for _, kind := range []string{"balance", "checkin", "sample", "refresh"} {
			t.Run(target+"/"+kind, func(t *testing.T) {
				store, _, event, path := siteOutcomeFixture(t)
				event.Kind = kind
				switch kind {
				case "checkin":
					event.Balance, event.Currency = nil, ""
					event.Checkin = &model.SiteOutcomeCheckin{AttemptID: 11, RunID: 12, AttemptNo: 1, Status: "success"}
				case "sample":
					event.Sample = &model.SiteOutcomeSample{ScheduledAt: 1000, Status: "success"}
				case "refresh":
					event.Refresh = &model.SiteOutcomeRefresh{Status: "success", AccountStatus: "healthy"}
				}
				ctx := context.Background()
				var err error
				if target == "account" {
					err = store.DeleteSiteAccount(ctx, event.SiteAccountID)
				} else {
					err = store.DeleteSite(ctx, event.SiteID)
				}
				if err != nil {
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
				for attempt := 0; attempt < 2; attempt++ {
					if err := reopened.ApplySiteOutcome(ctx, event); err != nil {
						t.Fatalf("durable deletion witness must terminalize known %s result: %v", kind, err)
					}
				}
				_, hash, _ := event.Payload()
				receipt, err := reopened.GetSiteOutcomeReceipt(ctx, event.ID)
				if err != nil || receipt == nil || receipt.Hash != hash {
					t.Fatalf("deleted result lost its identity receipt: %+v %v", receipt, err)
				}
				conflict := event
				conflict.OccurredAt++
				if err := reopened.ApplySiteOutcome(ctx, conflict); !errors.Is(err, model.ErrSiteOutcomeConflict) {
					t.Fatalf("conflicting deleted outcome accepted: %v", err)
				}
				for _, table := range []string{"site_accounts", "site_tasks", "site_account_balance_snapshots", "site_account_native_quotas", "checkin_attempts", "checkin_runs"} {
					var count int
					if err := reopened.(outcomeSQL).QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&count); err != nil || count != 0 {
						t.Fatalf("deleted result recreated %s: %d %v", table, count, err)
					}
				}
				unknown := event
				unknown.ID, unknown.SiteAccountID = "unknown:deleted-site", 999999
				if err := reopened.ApplySiteOutcome(ctx, unknown); err == nil {
					t.Fatal("site deletion must not authorize an unknown account")
				}
				wrongSite := event
				wrongSite.ID, wrongSite.SiteID = "wrong:deleted-account", 999999
				if err := reopened.ApplySiteOutcome(ctx, wrongSite); err == nil {
					t.Fatal("account tombstone must match the original site")
				}
			})
		}
	}
}

func TestF04DeletionWitnessAndTargetDeletionAreAtomic(t *testing.T) {
	for _, target := range []string{"account", "site"} {
		for _, failure := range []string{"witness", "target"} {
			t.Run(target+"/"+failure, func(t *testing.T) {
				store, _, event, _ := siteOutcomeFixture(t)
				ctx := context.Background()
				db := store.(outcomeSQL)
				table, operation := "site_outcome_target_tombstones", "INSERT"
				if failure == "target" {
					table, operation = "site_accounts", "DELETE"
					if target == "site" {
						table = "sites"
					}
				}
				if _, err := db.ExecContext(ctx, "CREATE TRIGGER fail_target_deletion BEFORE "+operation+" ON "+table+" BEGIN SELECT RAISE(ABORT,'deletion storage failed'); END"); err != nil {
					t.Fatal(err)
				}
				var err error
				if target == "site" {
					err = store.DeleteSite(ctx, event.SiteID)
				} else {
					err = store.DeleteSiteAccount(ctx, event.SiteAccountID)
				}
				if err == nil || !strings.Contains(err.Error(), "deletion storage failed") {
					t.Fatalf("deletion SQL failure must abort transaction: %v", err)
				}
				if _, err := store.GetSiteAccount(ctx, event.SiteAccountID); err != nil {
					t.Fatalf("account deleted despite rollback: %v", err)
				}
				if task, err := store.GetSiteTask(ctx, event.Task.ID); err != nil || task.Status != "running" {
					t.Fatalf("task deleted despite rollback: %+v %v", task, err)
				}
				var count int
				if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM site_outcome_target_tombstones`).Scan(&count); err != nil || count != 0 {
					t.Fatalf("rolled back deletion left a witness: %d %v", count, err)
				}
			})
		}
	}
}

func TestF04DeletionWitnessLookupSQLFailureDoesNotCommitReceipt(t *testing.T) {
	store, api, event, _ := siteOutcomeFixture(t)
	ctx := context.Background()
	if err := store.DeleteSiteAccount(ctx, event.SiteAccountID); err != nil {
		t.Fatal(err)
	}
	db := store.(outcomeSQL)
	if _, err := db.ExecContext(ctx, `ALTER TABLE site_outcome_target_tombstones RENAME TO unavailable_target_tombstones`); err != nil {
		t.Fatal(err)
	}
	if err := api.ApplySiteOutcome(ctx, event); err == nil || !strings.Contains(err.Error(), "site_outcome_target_tombstones") {
		t.Fatalf("deletion witness SQL error must remain explicit: %v", err)
	}
	if receipt, err := api.GetSiteOutcomeReceipt(ctx, event.ID); err != nil || receipt != nil {
		t.Fatalf("unverified deletion committed a receipt: %+v %v", receipt, err)
	}
	if _, err := db.ExecContext(ctx, `ALTER TABLE unavailable_target_tombstones RENAME TO site_outcome_target_tombstones`); err != nil {
		t.Fatal(err)
	}
	if err := api.ApplySiteOutcome(ctx, event); err != nil {
		t.Fatalf("verified deletion did not recover after SQL repair: %v", err)
	}
}
