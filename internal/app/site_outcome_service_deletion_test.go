package app

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/site/outcome"
)

type f04OutcomeSQL interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func TestReview20261214DeletedAccountPoisonsOutcomeRecovery(t *testing.T) {
	ctx := context.Background()
	store, event, journal, _ := r07ServiceOutcome(t)
	fault := &r07OutcomeFaultStore{Store: store, down: true}
	recovery := newSiteOutcomeService(fault, journal)
	if err := recovery.record(event); err == nil {
		t.Fatal("outage not injected")
	}
	if err := store.DeleteSiteAccount(ctx, event.SiteAccountID); err != nil {
		t.Fatal(err)
	}
	fault.down = false
	for attempt := 0; attempt < 2; attempt++ {
		if err := recovery.bootstrap(ctx); err != nil {
			t.Errorf("attempt %d: deleted outcome must terminate recovery: %v", attempt, err)
		}
	}
	if err := recovery.ready(ctx); err != nil {
		t.Fatalf("deleted target permanently blocks all site work: %v", err)
	}
	if count, err := journal.Count(ctx); err != nil || count != 0 {
		t.Fatalf("deleted result still pending: %d %v", count, err)
	}
	if receipt, err := store.GetSiteOutcomeReceipt(ctx, event.ID); err != nil || receipt == nil {
		t.Fatalf("deleted result lost its audit receipt: %+v %v", receipt, err)
	}
}

func TestF04DeletedOutcomeReplayAllowsOtherAccountAfterRestart(t *testing.T) {
	for _, deletion := range []string{"account", "site", "soft account", "soft site"} {
		t.Run(deletion, func(t *testing.T) {
			ctx := context.Background()
			store, event, journal, path := r07ServiceOutcome(t)
			otherSite, err := store.CreateSite(ctx, &model.Site{Name: "f04-other", BaseURL: "https://other.invalid", Enabled: true, TagsJSON: "[]"})
			if err != nil {
				t.Fatal(err)
			}
			otherAccount, err := store.CreateSiteAccount(ctx, &model.SiteAccount{SiteID: otherSite.ID, Label: "other", Enabled: true, Status: "healthy", BalanceCurrency: "CNY"})
			if err != nil {
				t.Fatal(err)
			}
			other := event
			other.ID, other.SiteID, other.SiteAccountID, other.Task = "balance:other", otherSite.ID, otherAccount.ID, nil
			other.OccurredAt++
			fault := &r07OutcomeFaultStore{Store: store, down: true}
			service := newSiteOutcomeService(fault, journal)
			if err := service.record(event); !errors.Is(err, errSiteOutcomePending) {
				t.Fatalf("outage must leave known event pending: %v", err)
			}
			if err := journal.Append(ctx, other); err != nil {
				t.Fatal(err)
			}
			switch deletion {
			case "account":
				err = store.DeleteSiteAccount(ctx, event.SiteAccountID)
			case "site":
				err = store.DeleteSite(ctx, event.SiteID)
			case "soft account":
				_, err = store.(f04OutcomeSQL).ExecContext(ctx, `UPDATE site_accounts SET deleted_at=? WHERE id=?`, event.OccurredAt+1, event.SiteAccountID)
			case "soft site":
				_, err = store.(f04OutcomeSQL).ExecContext(ctx, `UPDATE sites SET deleted_at=? WHERE id=?`, event.OccurredAt+1, event.SiteID)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := journal.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, err := outcome.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = reopened.Close() }()
			restarted := newSiteOutcomeService(store, reopened)
			restarted.startupPending = true
			for attempt := 0; attempt < 2; attempt++ {
				if err := restarted.bootstrap(ctx); err != nil {
					t.Fatalf("deleted event blocks independent account: %v", err)
				}
			}
			if err := restarted.ready(ctx); err != nil {
				t.Fatalf("startup admission still blocked: %v", err)
			}
			if count, err := reopened.Count(ctx); err != nil || count != 0 {
				t.Fatalf("pending results=%d %v", count, err)
			}
			account, err := store.GetSiteAccount(ctx, otherAccount.ID)
			if err != nil || account.Balance == nil || *account.Balance != 77.25 {
				t.Fatalf("other account outcome lost: %+v %v", account, err)
			}
			for _, applied := range []model.SiteOutcome{event, other} {
				_, hash, _ := applied.Payload()
				receipt, err := store.GetSiteOutcomeReceipt(ctx, applied.ID)
				if err != nil || receipt == nil || receipt.Hash != hash {
					t.Fatalf("audit receipt missing for %s: %+v %v", applied.ID, receipt, err)
				}
			}
			if err := restarted.record(event); err != nil {
				t.Fatalf("repeated deleted event must remain idempotent: %v", err)
			}
		})
	}
}

func TestF04UnknownAccountRemainsPendingAcrossRestart(t *testing.T) {
	ctx := context.Background()
	store, event, journal, path := r07ServiceOutcome(t)
	event.SiteAccountID = 999999
	if err := newSiteOutcomeService(store, journal).record(event); !errors.Is(err, errSiteOutcomePending) {
		t.Fatalf("unknown account must remain an explicit recovery error: %v", err)
	}
	if err := journal.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := outcome.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	restarted := newSiteOutcomeService(store, reopened)
	if err := restarted.bootstrap(ctx); !errors.Is(err, errSiteOutcomePending) {
		t.Fatalf("unknown account silently discarded after restart: %v", err)
	}
	if err := restarted.ready(ctx); err == nil {
		t.Fatal("unknown result must remain visible through admission")
	}
	if count, err := reopened.Count(ctx); err != nil || count != 1 {
		t.Fatalf("unknown result must remain recoverable: %d %v", count, err)
	}
	if receipt, err := store.GetSiteOutcomeReceipt(ctx, event.ID); err != nil || receipt != nil {
		t.Fatalf("unknown account incorrectly received terminal receipt: %+v %v", receipt, err)
	}
}

func TestF04DeletedOutcomeSQLFailureDoesNotAcknowledgeJournal(t *testing.T) {
	ctx := context.Background()
	store, event, journal, _ := r07ServiceOutcome(t)
	db := store.(f04OutcomeSQL)
	if _, err := db.ExecContext(ctx, `UPDATE site_accounts SET deleted_at=? WHERE id=?`, event.OccurredAt+1, event.SiteAccountID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `CREATE TRIGGER fail_deleted_receipt BEFORE INSERT ON site_outcome_receipts BEGIN SELECT RAISE(ABORT,'receipt unavailable'); END`); err != nil {
		t.Fatal(err)
	}
	service := newSiteOutcomeService(store, journal)
	if err := service.record(event); !errors.Is(err, errSiteOutcomePending) || !strings.Contains(err.Error(), "receipt unavailable") {
		t.Fatalf("ordinary SQL failure must remain a visible recovery error: %v", err)
	}
	if count, err := journal.Count(ctx); err != nil || count != 1 {
		t.Fatalf("failed SQL prematurely acknowledged journal: %d %v", count, err)
	}
	if receipt, err := store.GetSiteOutcomeReceipt(ctx, event.ID); err != nil || receipt != nil {
		t.Fatalf("failed SQL committed terminal receipt: %+v %v", receipt, err)
	}
	if _, err := db.ExecContext(ctx, `DROP TRIGGER fail_deleted_receipt`); err != nil {
		t.Fatal(err)
	}
	if err := service.bootstrap(ctx); err != nil {
		t.Fatalf("deleted result did not recover after SQL repair: %v", err)
	}
	if err := service.ready(ctx); err != nil {
		t.Fatalf("repaired SQL still blocks admission: %v", err)
	}
}
