package outcome

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/yzgolden86/PivotFlow/internal/model"
)

func testEvent(id string, at int64) model.SiteOutcome {
	balance := 77.25
	return model.SiteOutcome{ID: id, Kind: "balance", SiteID: 1, SiteAccountID: 2, OccurredAt: at, LocalDay: "2026-12-09",
		Balance: &balance, Currency: "CNY", Task: &model.SiteOutcomeTask{ID: "st_test", Status: "success", ResultRef: "site_account:2", ProgressJSON: `{"completed":1,"total":1}`}}
}

func openJournal(t *testing.T) (*Journal, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "private", "site-outcomes.db")
	j, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := j.Close(); err != nil {
			t.Error(err)
		}
	})
	return j, path
}

func TestJournalReopenReturnsImmutableKnownOutcomesUntilAcknowledged(t *testing.T) {
	ctx := context.Background()
	j, path := openJournal(t)
	b, a := testEvent("balance:b", 2000), testEvent("balance:a", 1000)
	for _, e := range []model.SiteOutcome{b, a, b} {
		if err := j.Append(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	*b.Balance = 0 // caller-owned memory must never mutate a durable observation.
	pending, err := j.Pending(ctx, 1)
	if err != nil || len(pending) != 1 || !reflect.DeepEqual(pending[0], a) {
		t.Fatalf("pending=%+v %v", pending, err)
	}
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	pending, err = reopened.Pending(ctx, 10)
	if err != nil || len(pending) != 2 || *pending[1].Balance != 77.25 {
		t.Fatalf("reopened outcomes=%+v %v", pending, err)
	}
	if err := reopened.Ack(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := reopened.Ack(ctx, a); err != nil {
		t.Fatal(err)
	}
	pending, err = reopened.Pending(ctx, 10)
	if err != nil || len(pending) != 1 || pending[0].ID != "balance:b" {
		t.Fatalf("ack removed another event: %+v %v", pending, err)
	}
}

func TestJournalEventIdentityRemainsImmutableAfterAck(t *testing.T) {
	ctx := context.Background()
	j, _ := openJournal(t)
	e := testEvent("balance:stable", 1000)
	if err := j.Append(ctx, e); err != nil {
		t.Fatal(err)
	}
	changed := e
	changed.Currency = "USD"
	if err := j.Append(ctx, changed); !errors.Is(err, model.ErrSiteOutcomeConflict) {
		t.Fatalf("conflict=%v", err)
	}
	if err := j.Ack(ctx, changed); !errors.Is(err, model.ErrSiteOutcomeConflict) {
		t.Fatalf("wrong hash ack=%v", err)
	}
	if err := j.Ack(ctx, e); err != nil {
		t.Fatal(err)
	}
	if err := j.Append(ctx, e); err != nil {
		t.Fatal(err)
	}
	if err := j.Append(ctx, changed); !errors.Is(err, model.ErrSiteOutcomeConflict) {
		t.Fatalf("conflict after ack=%v", err)
	}
	pending, err := j.Pending(ctx, 10)
	if err != nil || len(pending) != 0 {
		t.Fatalf("acknowledged identity was resurrected: %+v %v", pending, err)
	}
}

func TestJournalRejectsInvalidResultBeforeItCanPoisonRecovery(t *testing.T) {
	ctx := context.Background()
	j, _ := openJournal(t)
	for _, tc := range []struct {
		name  string
		alter func(*model.SiteOutcome)
	}{
		{"id", func(e *model.SiteOutcome) { e.ID = " " }},
		{"id too long", func(e *model.SiteOutcome) { e.ID = strings.Repeat("x", 192) }},
		{"account", func(e *model.SiteOutcome) { e.SiteAccountID = 0 }},
		{"date", func(e *model.SiteOutcome) { e.LocalDay = "2026-02-30" }},
		{"currency", func(e *model.SiteOutcome) { e.Currency = "" }},
		{"NaN", func(e *model.SiteOutcome) { v := math.NaN(); e.Balance = &v }},
		{"Inf", func(e *model.SiteOutcome) { v := math.Inf(1); e.Balance = &v }},
		{"unsupported kind", func(e *model.SiteOutcome) { e.Kind = "credential" }},
		{"unsupported task status", func(e *model.SiteOutcome) { e.Task.Status = "made_up" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := testEvent("balance:invalid", 1000)
			tc.alter(&e)
			if err := j.Append(ctx, e); err == nil {
				t.Fatal("invalid result was accepted")
			}
		})
	}
	pending, err := j.Pending(ctx, 10)
	if err != nil || len(pending) != 0 {
		t.Fatalf("invalid event retained: %+v %v", pending, err)
	}
	zero := testEvent("balance:zero", 1000)
	*zero.Balance = 0
	if err := j.Append(ctx, zero); err != nil {
		t.Fatalf("zero balance rejected: %v", err)
	}
}

func TestJournalWriteFailureAndCancellationPreservePendingResults(t *testing.T) {
	ctx := context.Background()
	j, _ := openJournal(t)
	e := testEvent("balance:durable", 1000)
	if err := j.Append(ctx, e); err != nil {
		t.Fatal(err)
	}
	if _, err := j.db.ExecContext(ctx, `PRAGMA query_only=ON`); err != nil {
		t.Fatal(err)
	}
	if err := j.Check(ctx); err == nil {
		t.Fatal("health probe reported writable on read-only database")
	}
	if err := j.Append(ctx, testEvent("balance:lost", 2000)); err == nil {
		t.Fatal("append ignored write failure")
	}
	if err := j.Ack(ctx, e); err == nil {
		t.Fatal("ack ignored write failure")
	}
	if _, err := j.db.ExecContext(ctx, `PRAGMA query_only=OFF`); err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := j.Append(cancelled, e); !errors.Is(err, context.Canceled) {
		t.Fatalf("append cancellation=%v", err)
	}
	if err := j.Ack(cancelled, e); !errors.Is(err, context.Canceled) {
		t.Fatalf("ack cancellation=%v", err)
	}
	if _, err := j.Pending(cancelled, 10); !errors.Is(err, context.Canceled) {
		t.Fatalf("pending cancellation=%v", err)
	}
	if err := j.Check(ctx); err != nil {
		t.Fatal(err)
	}
	pending, err := j.Pending(ctx, 10)
	if err != nil || len(pending) != 1 || !reflect.DeepEqual(pending[0], e) {
		t.Fatalf("durable event lost: %+v %v", pending, err)
	}
}

func TestJournalDamagedPayloadStopsRecoveryWithoutDroppingRows(t *testing.T) {
	ctx := context.Background()
	j, _ := openJournal(t)
	e := testEvent("balance:damaged", 1000)
	if err := j.Append(ctx, e); err != nil {
		t.Fatal(err)
	}
	if _, err := j.db.ExecContext(ctx, `UPDATE site_outcome_events SET event_json=? WHERE id=?`, []byte(`{"id":"forged"}`), e.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := j.Pending(ctx, 10); err == nil {
		t.Fatal("damaged payload accepted for replay")
	}
	var count int
	if err := j.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM site_outcome_events WHERE acknowledged=0`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("damaged row discarded: %d %v", count, err)
	}
}

func TestJournalRequiresDurablePathAndRefusesAnotherDatabase(t *testing.T) {
	for _, path := range []string{"", ":memory:", "file::memory:", "file:journal.db"} {
		if j, err := Open(path); err == nil {
			_ = j.Close()
			t.Fatalf("unsafe path %q accepted", path)
		}
	}
	path := filepath.Join(t.TempDir(), "primary.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE site_accounts(id INTEGER PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	if j, err := Open(path); err == nil {
		_ = j.Close()
		t.Fatal("primary database accepted as sidecar journal")
	}
}

func TestJournalConcurrentDuplicateAppendsAndConnectionReplacement(t *testing.T) {
	j, _ := openJournal(t)
	ctx := context.Background()
	e := testEvent("balance:concurrent", 1000)
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for range 16 {
		wg.Go(func() { errs <- j.Append(ctx, e) })
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	j.db.SetMaxIdleConns(0)
	if err := j.Check(ctx); err != nil {
		t.Fatal(err)
	}
	var syncMode int
	if err := j.db.QueryRowContext(ctx, `PRAGMA synchronous`).Scan(&syncMode); err != nil || syncMode != 2 {
		t.Fatalf("replacement connection durability=%d %v", syncMode, err)
	}
	pending, err := j.Pending(ctx, 10)
	if err != nil || len(pending) != 1 {
		t.Fatalf("duplicate append created extra events: %+v %v", pending, err)
	}
	if _, err := j.Pending(ctx, 0); err == nil {
		t.Fatal("unbounded pending scan accepted")
	}
}
