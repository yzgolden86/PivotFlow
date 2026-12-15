package storage

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"sync"
	"testing"

	"github.com/yzgolden86/PivotFlow/internal/model"
)

type siteOutcomeStore interface {
	ApplySiteOutcome(context.Context, model.SiteOutcome) error
	GetSiteOutcomeReceipt(context.Context, string) (*model.SiteOutcomeReceipt, error)
}

type outcomeSQL interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func siteOutcomeFixture(t *testing.T) (Store, siteOutcomeStore, model.SiteOutcome, string) {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "primary.db")
	store, err := CreateSQLiteStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	api, ok := store.(siteOutcomeStore)
	if !ok {
		t.Fatal("primary does not implement atomic site outcome receipts")
	}
	site, err := store.CreateSite(ctx, &model.Site{Name: "outcome", Platform: "new-api-family", BaseURL: "https://synthetic.example", Enabled: true, Timezone: "Asia/Shanghai", TagsJSON: "[]"})
	if err != nil {
		t.Fatal(err)
	}
	account, err := store.CreateSiteAccount(ctx, &model.SiteAccount{SiteID: site.ID, Label: "keep my label", Enabled: true, AutoRefresh: false, CredentialType: "access_token", CredentialCiphertext: "synthetic-encrypted", CredentialKeyVersion: "test", Status: "healthy", BalanceCurrency: "CNY"})
	if err != nil {
		t.Fatal(err)
	}
	task := &model.SiteTask{ID: "st_balance", Kind: "refresh", SiteID: site.ID, SiteAccountID: account.ID, Status: "running", ProgressJSON: "{}", CreatedAt: 1000}
	if err := store.CreateSiteTask(ctx, task); err != nil {
		t.Fatal(err)
	}
	balance := 77.25
	event := model.SiteOutcome{ID: "balance:st_balance", Kind: "balance", SiteID: site.ID, SiteAccountID: account.ID, OccurredAt: 2000, LocalDay: "2026-12-09", Balance: &balance, Currency: "CNY", Task: &model.SiteOutcomeTask{ID: task.ID, Status: "success", ResultRef: "site_account:1", ProgressJSON: `{"completed":1,"total":1}`}}
	return store, api, event, path
}

func TestR07PrimaryBalanceOutcomeAndReceiptAreAtomicOnEveryWriteFailure(t *testing.T) {
	for _, tc := range []struct{ name, trigger string }{
		{"account", `CREATE TRIGGER fail_outcome BEFORE UPDATE ON site_accounts BEGIN SELECT RAISE(ABORT,'injected account failure'); END`},
		{"snapshot", `CREATE TRIGGER fail_outcome BEFORE INSERT ON site_account_balance_snapshots BEGIN SELECT RAISE(ABORT,'injected snapshot failure'); END`},
		{"task", `CREATE TRIGGER fail_outcome BEFORE UPDATE ON site_tasks BEGIN SELECT RAISE(ABORT,'injected task failure'); END`},
		{"receipt", `CREATE TRIGGER fail_outcome BEFORE INSERT ON site_outcome_receipts BEGIN SELECT RAISE(ABORT,'injected receipt failure'); END`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, api, event, _ := siteOutcomeFixture(t)
			ctx := context.Background()
			db := store.(outcomeSQL)
			if _, err := db.ExecContext(ctx, tc.trigger); err != nil {
				t.Fatal(err)
			}
			if err := api.ApplySiteOutcome(ctx, event); err == nil {
				t.Fatal("write failure reported success")
			}
			account, err := store.GetSiteAccount(ctx, event.SiteAccountID)
			if err != nil || account.Balance != nil || account.BalanceUpdatedAt != 0 {
				t.Fatalf("partial account commit: %+v %v", account, err)
			}
			snapshots, err := store.ListSiteAccountBalanceSnapshots(ctx, "", "")
			if err != nil || len(snapshots) != 0 {
				t.Fatalf("partial snapshot commit: %+v %v", snapshots, err)
			}
			task, err := store.GetSiteTask(ctx, event.Task.ID)
			if err != nil || task.Status != "running" {
				t.Fatalf("partial task commit: %+v %v", task, err)
			}
			receipt, err := api.GetSiteOutcomeReceipt(ctx, event.ID)
			if err != nil || receipt != nil {
				t.Fatalf("receipt survived rollback: %+v %v", receipt, err)
			}
			if _, err := db.ExecContext(ctx, `DROP TRIGGER fail_outcome`); err != nil {
				t.Fatal(err)
			}
			if err := api.ApplySiteOutcome(ctx, event); err != nil {
				t.Fatal(err)
			}
			account, err = store.GetSiteAccount(ctx, event.SiteAccountID)
			if err != nil || account.Balance == nil || *account.Balance != 77.25 {
				t.Fatalf("known result not recovered: %+v %v", account, err)
			}
			task, err = store.GetSiteTask(ctx, event.Task.ID)
			if err != nil || task.Status != "success" {
				t.Fatalf("task not finalized: %+v %v", task, err)
			}
			receipt, err = api.GetSiteOutcomeReceipt(ctx, event.ID)
			_, hash, _ := event.Payload()
			if err != nil || receipt == nil || receipt.Hash != hash {
				t.Fatalf("missing authoritative receipt: %+v %v", receipt, err)
			}
		})
	}
}

func TestR07PrimaryDuplicateRecoveryAndConflictsSurviveReopen(t *testing.T) {
	store, api, event, path := siteOutcomeFixture(t)
	ctx := context.Background()
	if err := api.ApplySiteOutcome(ctx, event); err != nil {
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
	api = reopened.(siteOutcomeStore)
	if err := api.ApplySiteOutcome(ctx, event); err != nil {
		t.Fatal(err)
	}
	conflict := event
	conflict.Currency = "USD"
	if err := api.ApplySiteOutcome(ctx, conflict); !errors.Is(err, model.ErrSiteOutcomeConflict) {
		t.Fatalf("conflict=%v", err)
	}
	snapshots, err := reopened.ListSiteAccountBalanceSnapshots(ctx, "", "")
	if err != nil || len(snapshots) != 1 || snapshots[0].Currency != "CNY" || snapshots[0].Balance != 77.25 {
		t.Fatalf("conflicting/duplicate effect: %+v %v", snapshots, err)
	}
	account, err := reopened.GetSiteAccount(ctx, event.SiteAccountID)
	if err != nil || account.Label != "keep my label" || !account.Enabled || account.AutoRefresh || account.CredentialCiphertext != "synthetic-encrypted" {
		t.Fatalf("observation rewrote management intent: %+v %v", account, err)
	}
}

func TestR07PrimaryLateBalanceCannotRegressCurrentOrDailyObservation(t *testing.T) {
	store, api, event, _ := siteOutcomeFixture(t)
	ctx := context.Background()
	if err := api.ApplySiteOutcome(ctx, event); err != nil {
		t.Fatal(err)
	}
	old := event
	old.ID = "balance:old"
	old.OccurredAt = 1000
	old.Task = nil
	zero := 0.0
	old.Balance = &zero
	if err := api.ApplySiteOutcome(ctx, old); err != nil {
		t.Fatal(err)
	}
	account, err := store.GetSiteAccount(ctx, event.SiteAccountID)
	if err != nil || account.Balance == nil || *account.Balance != 77.25 || account.BalanceUpdatedAt != 2000 {
		t.Fatalf("late event regressed current: %+v %v", account, err)
	}
	snapshots, err := store.ListSiteAccountBalanceSnapshots(ctx, "", "")
	if err != nil || len(snapshots) != 1 || snapshots[0].Balance != 77.25 || snapshots[0].UpdatedAt != 2000 {
		t.Fatalf("late event regressed daily: %+v %v", snapshots, err)
	}
}

func TestR07PrimaryConcurrentDuplicateEventsProduceOneReceipt(t *testing.T) {
	store, api, event, _ := siteOutcomeFixture(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	errs := make(chan error, 12)
	for range 12 {
		wg.Go(func() { errs <- api.ApplySiteOutcome(ctx, event) })
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	var count int
	if err := store.(outcomeSQL).QueryRowContext(ctx, `SELECT COUNT(*) FROM site_outcome_receipts`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("receipt count=%d %v", count, err)
	}
}

func checkinOutcomeFixture(t *testing.T) (Store, siteOutcomeStore, model.SiteOutcome) {
	t.Helper()
	store, api, e, _ := siteOutcomeFixture(t)
	ctx := context.Background()
	if _, err := store.(outcomeSQL).ExecContext(ctx, `UPDATE site_tasks SET kind='checkin' WHERE id=?`, e.Task.ID); err != nil {
		t.Fatal(err)
	}
	run, err := store.CreateCheckinRun(ctx, &model.CheckinRun{Trigger: "manual", LocalDay: e.LocalDay, Timezone: "Asia/Shanghai", Status: "running", Total: 1})
	if err != nil {
		t.Fatal(err)
	}
	attempt, err := store.CreateCheckinAttempt(ctx, &model.CheckinAttempt{RunID: run.ID, SiteAccountID: e.SiteAccountID, ProviderID: "new-api-family", LocalDay: e.LocalDay, TriggerScope: "manual:st_balance", Status: "in_flight", AttemptNo: 1, StartedAt: 1000})
	if err != nil {
		t.Fatal(err)
	}
	e.ID, e.Kind, e.Balance, e.Currency = "checkin:1:1", "checkin", nil, ""
	e.Checkin = &model.SiteOutcomeCheckin{AttemptID: attempt.ID, RunID: run.ID, AttemptNo: 1, Status: "success", RewardText: "synthetic reward", Message: "synthetic confirmed success"}
	e.Task.ResultRef = "checkin_run:1"
	return store, api, e
}

func TestR07PrimaryCheckinFactAndTaskCannotCommitPartially(t *testing.T) {
	for _, table := range []string{"checkin_attempts", "checkin_runs", "site_accounts", "site_tasks", "site_outcome_receipts"} {
		t.Run(table, func(t *testing.T) {
			store, api, e := checkinOutcomeFixture(t)
			ctx := context.Background()
			db := store.(outcomeSQL)
			operation := "UPDATE"
			if table == "site_outcome_receipts" {
				operation = "INSERT"
			}
			if _, err := db.ExecContext(ctx, "CREATE TRIGGER fail_checkin BEFORE "+operation+" ON "+table+" BEGIN SELECT RAISE(ABORT,'synthetic checkin failure'); END"); err != nil {
				t.Fatal(err)
			}
			if err := api.ApplySiteOutcome(ctx, e); err == nil {
				t.Fatal("checkin write failure was ignored")
			}
			attempts, err := store.ListCheckinAttempts(ctx, e.SiteAccountID, 10)
			if err != nil || len(attempts) != 1 || attempts[0].Status != "in_flight" {
				t.Fatalf("attempt partially committed: %+v %v", attempts, err)
			}
			run, err := store.GetCheckinRun(ctx, e.Checkin.RunID)
			if err != nil || run.Status != "running" || run.SuccessCount != 0 {
				t.Fatalf("run partially committed: %+v %v", run, err)
			}
			task, err := store.GetSiteTask(ctx, e.Task.ID)
			if err != nil || task.Status != "running" {
				t.Fatalf("task partially committed: %+v %v", task, err)
			}
			receipt, err := api.GetSiteOutcomeReceipt(ctx, e.ID)
			if err != nil || receipt != nil {
				t.Fatalf("receipt partially committed: %+v %v", receipt, err)
			}
			if _, err := db.ExecContext(ctx, `DROP TRIGGER fail_checkin`); err != nil {
				t.Fatal(err)
			}
			if err := api.ApplySiteOutcome(ctx, e); err != nil {
				t.Fatal(err)
			}
			if err := api.ApplySiteOutcome(ctx, e); err != nil {
				t.Fatal(err)
			}
			run, err = store.GetCheckinRun(ctx, e.Checkin.RunID)
			if err != nil || run.Status != "success" || run.SuccessCount != 1 {
				t.Fatalf("run not settled once: %+v %v", run, err)
			}
			account, err := store.GetSiteAccount(ctx, e.SiteAccountID)
			if err != nil || account.LastCheckinStatus != "success" || account.LastCheckinAt != 2000 || account.Balance != nil {
				t.Fatalf("confirmed fact lost/invented balance: %+v %v", account, err)
			}
		})
	}
}

func TestR07PrimaryUnknownCheckinCannotInventSuccess(t *testing.T) {
	store, api, e := checkinOutcomeFixture(t)
	e.Checkin.Status, e.Checkin.ErrorCode, e.Task.Status, e.Task.Error = "unknown", "checkin_outcome_unknown", "unknown", "checkin_outcome_unknown"
	if err := api.ApplySiteOutcome(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	account, err := store.GetSiteAccount(context.Background(), e.SiteAccountID)
	if err != nil || account.LastCheckinStatus != "unknown" || account.LastCheckinAt != 0 {
		t.Fatalf("unknown became success: %+v %v", account, err)
	}
	attempts, err := store.ListCheckinAttempts(context.Background(), e.SiteAccountID, 10)
	if err != nil || len(attempts) != 1 || attempts[0].Status != "unknown" {
		t.Fatalf("unknown attempt missing: %+v %v", attempts, err)
	}
}

func TestR07PrimaryCheckinRejectsWrongAttemptGeneration(t *testing.T) {
	store, api, e := checkinOutcomeFixture(t)
	ctx := context.Background()
	if _, err := store.(outcomeSQL).ExecContext(ctx, `UPDATE checkin_attempts SET attempt_no=2 WHERE id=?`, e.Checkin.AttemptID); err != nil {
		t.Fatal(err)
	}
	if err := api.ApplySiteOutcome(ctx, e); err == nil {
		t.Fatal("stale checkin generation accepted")
	}
	receipt, err := api.GetSiteOutcomeReceipt(ctx, e.ID)
	if err != nil || receipt != nil {
		t.Fatalf("stale receipt committed: %+v %v", receipt, err)
	}
}

type checkinClaimStore interface {
	BeginSiteCheckin(context.Context, *model.CheckinRun, *model.CheckinAttempt, string) (*model.CheckinRun, *model.CheckinAttempt, error)
	ClaimSiteCheckin(context.Context, *model.CheckinAttempt, string) (*model.CheckinAttempt, error)
	MarkSiteCheckinSent(context.Context, int64, int, string, int64) (bool, error)
	RecoverSiteCheckins(context.Context, int64) error
	ClaimSiteCheckinRecovery(context.Context, int64, int, int64, string, string, int64) (*model.SiteCheckinRecoveryClaim, error)
}

func TestR07PrimaryBeginCheckinAndRunCommitAtomically(t *testing.T) {
	store, _, e, _ := siteOutcomeFixture(t)
	ctx := context.Background()
	api := store.(checkinClaimStore)
	db := store.(outcomeSQL)
	if _, err := db.ExecContext(ctx, `CREATE TRIGGER fail_claim_insert BEFORE INSERT ON checkin_attempts BEGIN SELECT RAISE(ABORT,'injected claim failure'); END`); err != nil {
		t.Fatal(err)
	}
	run := &model.CheckinRun{Trigger: "atomic", LocalDay: e.LocalDay, Timezone: "Asia/Shanghai", Status: "running", Total: 1}
	attempt := &model.CheckinAttempt{SiteAccountID: e.SiteAccountID, ProviderID: "new-api-family", LocalDay: e.LocalDay, TriggerScope: "manual:atomic", Status: "prepared"}
	if _, _, err := api.BeginSiteCheckin(ctx, run, attempt, "st_atomic"); err == nil {
		t.Fatal("claim write failure reported a begun run")
	}
	var runs int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM checkin_runs WHERE trigger_type='atomic'`).Scan(&runs); err != nil || runs != 0 {
		t.Fatalf("failed claim left orphan runs=%d err=%v", runs, err)
	}
	if _, err := db.ExecContext(ctx, `DROP TRIGGER fail_claim_insert`); err != nil {
		t.Fatal(err)
	}
}

func TestR07PrimaryPreparedTakeoverSettlesSupersededRunAndTask(t *testing.T) {
	store, _, e, _ := siteOutcomeFixture(t)
	ctx := context.Background()
	api := store.(checkinClaimStore)
	firstTask := &model.SiteTask{ID: "st_first", Kind: "checkin", SiteID: e.SiteID, SiteAccountID: e.SiteAccountID, Status: "running", ProgressJSON: "{}", CreatedAt: 1000}
	secondTask := &model.SiteTask{ID: "st_second", Kind: "checkin", SiteID: e.SiteID, SiteAccountID: e.SiteAccountID, Status: "running", ProgressJSON: "{}", CreatedAt: 1001}
	for _, task := range []*model.SiteTask{firstTask, secondTask} {
		if err := store.CreateSiteTask(ctx, task); err != nil {
			t.Fatal(err)
		}
	}
	firstRun, first, err := api.BeginSiteCheckin(ctx,
		&model.CheckinRun{Trigger: "manual", LocalDay: e.LocalDay, Timezone: "Asia/Shanghai", Status: "running", Total: 1},
		&model.CheckinAttempt{SiteAccountID: e.SiteAccountID, ProviderID: "new-api-family", LocalDay: e.LocalDay, TriggerScope: "manual:takeover", Status: "prepared"},
		firstTask.ID)
	if err != nil {
		t.Fatal(err)
	}
	secondRun, second, err := api.BeginSiteCheckin(ctx,
		&model.CheckinRun{Trigger: "schedule", LocalDay: e.LocalDay, Timezone: "Asia/Shanghai", Status: "running", Total: 1},
		&model.CheckinAttempt{SiteAccountID: e.SiteAccountID, ProviderID: "new-api-family", LocalDay: e.LocalDay, TriggerScope: "daily", Status: "prepared"},
		secondTask.ID)
	if err != nil {
		t.Fatal(err)
	}
	if secondRun.ID == firstRun.ID || second.TaskID != secondTask.ID || second.AttemptNo != first.AttemptNo+1 {
		t.Fatalf("new ownership is inconsistent: first=%+v second=%+v", first, second)
	}
	oldRun, err := store.GetCheckinRun(ctx, firstRun.ID)
	if err != nil || oldRun.Status != model.SiteTaskStatusCancelled || oldRun.LastError != "checkin_claim_superseded" || oldRun.FinishedAt == 0 {
		t.Fatalf("superseded run=%+v err=%v", oldRun, err)
	}
	oldTask, err := store.GetSiteTask(ctx, firstTask.ID)
	if err != nil || oldTask.Status != model.SiteTaskStatusCancelled || oldTask.Error != "checkin_claim_superseded" || oldTask.FinishedAt == 0 {
		t.Fatalf("superseded task=%+v err=%v", oldTask, err)
	}
	if sent, err := api.MarkSiteCheckinSent(ctx, first.ID, first.AttemptNo, firstTask.ID, 1500); err != nil || sent {
		t.Fatalf("superseded owner sent=%v err=%v", sent, err)
	}
	if sent, err := api.MarkSiteCheckinSent(ctx, second.ID, second.AttemptNo, secondTask.ID, 1501); err != nil || !sent {
		t.Fatalf("new owner sent=%v err=%v", sent, err)
	}
}

func TestR07PrimaryRecoveryClaimIsStableAcrossConcurrencyAndReopen(t *testing.T) {
	store, _, e, path := siteOutcomeFixture(t)
	ctx := context.Background()
	api := store.(checkinClaimStore)
	run, err := store.CreateCheckinRun(ctx, &model.CheckinRun{Trigger: "manual", LocalDay: e.LocalDay, Timezone: "Asia/Shanghai", Status: "unknown", Total: 1})
	if err != nil {
		t.Fatal(err)
	}
	attempt, err := store.CreateCheckinAttempt(ctx, &model.CheckinAttempt{RunID: run.ID, SiteAccountID: e.SiteAccountID, ProviderID: "new-api-family", LocalDay: e.LocalDay, TriggerScope: "manual:recovery", Status: "unknown", AttemptNo: 1, StartedAt: 1000})
	if err != nil {
		t.Fatal(err)
	}
	second, err := CreateSQLiteStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = second.Close() }()
	secondAPI := second.(checkinClaimStore)

	start := make(chan struct{})
	type result struct {
		claim *model.SiteCheckinRecoveryClaim
		err   error
	}
	results := make(chan result, 2)
	for _, request := range []struct {
		store  checkinClaimStore
		source string
		now    int64
	}{
		{api, "operator", 3000},
		{secondAPI, "upstream_status", 4000},
	} {
		request := request
		go func() {
			<-start
			claim, err := request.store.ClaimSiteCheckinRecovery(ctx, attempt.ID, attempt.AttemptNo, attempt.SiteAccountID, attempt.LocalDay, request.source, request.now)
			results <- result{claim: claim, err: err}
		}()
	}
	close(start)
	var winner result
	conflicts := 0
	for range 2 {
		got := <-results
		switch {
		case got.err == nil:
			if winner.claim != nil {
				t.Fatal("two instances claimed the same recovery")
			}
			winner = got
		case errors.Is(got.err, model.ErrSiteCheckinDecisionConflict):
			conflicts++
		default:
			t.Fatalf("unexpected claim error: %v", got.err)
		}
	}
	if winner.claim == nil || conflicts != 1 {
		t.Fatalf("winner=%+v conflicts=%d", winner.claim, conflicts)
	}
	repeated, err := secondAPI.ClaimSiteCheckinRecovery(ctx, attempt.ID, attempt.AttemptNo, attempt.SiteAccountID, attempt.LocalDay, winner.claim.Source, 9000)
	if err != nil || repeated.DecidedAt != winner.claim.DecidedAt || repeated.RunID != run.ID {
		t.Fatalf("same decision was not idempotent: %+v %v", repeated, err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := CreateSQLiteStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	replayed, err := reopened.(checkinClaimStore).ClaimSiteCheckinRecovery(ctx, attempt.ID, attempt.AttemptNo, attempt.SiteAccountID, attempt.LocalDay, winner.claim.Source, 10000)
	if err != nil || replayed.DecidedAt != winner.claim.DecidedAt {
		t.Fatalf("decision identity changed after reopen: %+v %v", replayed, err)
	}
	var decisions int
	if err := reopened.(outcomeSQL).QueryRowContext(ctx, `SELECT COUNT(*) FROM site_checkin_decisions WHERE attempt_id=? AND attempt_no=?`, attempt.ID, attempt.AttemptNo).Scan(&decisions); err != nil || decisions != 1 {
		t.Fatalf("decision count=%d err=%v", decisions, err)
	}
}

func TestR07PrimaryCheckinPreparedClaimFencesManualAndSchedule(t *testing.T) {
	store, _, e, _ := siteOutcomeFixture(t)
	ctx := context.Background()
	api, ok := store.(checkinClaimStore)
	if !ok {
		t.Fatal("missing durable checkin send boundary")
	}
	run, err := store.CreateCheckinRun(ctx, &model.CheckinRun{Trigger: "manual", LocalDay: e.LocalDay, Timezone: "Asia/Shanghai", Status: "running", Total: 1})
	if err != nil {
		t.Fatal(err)
	}
	original := &model.CheckinAttempt{RunID: run.ID, SiteAccountID: e.SiteAccountID, ProviderID: "new-api-family", LocalDay: e.LocalDay, TriggerScope: "manual:test", Status: "prepared", AttemptNo: 1, StartedAt: 1000}
	first, err := api.ClaimSiteCheckin(ctx, original, "st_balance")
	if err != nil {
		t.Fatal(err)
	}
	next := *original
	next.TriggerScope = "daily"
	second, err := api.ClaimSiteCheckin(ctx, &next, "st_schedule")
	if err != nil {
		t.Fatal(err)
	}
	// Taking over a never-sent prepared claim invalidates its old sender.
	if sent, err := api.MarkSiteCheckinSent(ctx, first.ID, first.AttemptNo, "st_balance", 1500); err != nil || sent {
		t.Fatalf("superseded prepared task could send: %v %v", sent, err)
	}
	if sent, err := api.MarkSiteCheckinSent(ctx, second.ID, second.AttemptNo, "st_schedule", 1500); err != nil || !sent {
		t.Fatalf("current prepared task could not send: %v %v", sent, err)
	}
	if _, err := api.ClaimSiteCheckin(ctx, original, "st_third"); err == nil {
		t.Fatal("sent attempt was reclaimed")
	}
}

func TestR07PrimaryCheckinSendWriteFailureNeverAcknowledgesSend(t *testing.T) {
	store, _, e, _ := siteOutcomeFixture(t)
	ctx := context.Background()
	api, ok := store.(checkinClaimStore)
	if !ok {
		t.Fatal("missing durable checkin send boundary")
	}
	run, err := store.CreateCheckinRun(ctx, &model.CheckinRun{Trigger: "manual", LocalDay: e.LocalDay, Timezone: "Asia/Shanghai", Status: "running", Total: 1})
	if err != nil {
		t.Fatal(err)
	}
	a, err := api.ClaimSiteCheckin(ctx, &model.CheckinAttempt{RunID: run.ID, SiteAccountID: e.SiteAccountID, ProviderID: "new-api-family", LocalDay: e.LocalDay, TriggerScope: "daily", Status: "prepared", AttemptNo: 1, StartedAt: 1000}, "st_balance")
	if err != nil {
		t.Fatal(err)
	}
	db := store.(outcomeSQL)
	if _, err := db.ExecContext(ctx, `CREATE TRIGGER fail_send BEFORE UPDATE ON checkin_attempts WHEN NEW.status='in_flight' BEGIN SELECT RAISE(ABORT,'send persistence failed'); END`); err != nil {
		t.Fatal(err)
	}
	if sent, err := api.MarkSiteCheckinSent(ctx, a.ID, a.AttemptNo, "st_balance", 1500); err == nil || sent {
		t.Fatalf("unconfirmed send boundary accepted: %v %v", sent, err)
	}
	attempts, err := store.ListCheckinAttempts(ctx, e.SiteAccountID, 10)
	if err != nil || len(attempts) != 1 || attempts[0].Status != "prepared" {
		t.Fatalf("failed send partially changed attempt: %+v %v", attempts, err)
	}
}

func TestR07PrimaryRestartMarksSentAndLegacyAttemptsUnknownWithoutSending(t *testing.T) {
	for _, status := range []string{"running", "in_flight"} {
		t.Run(status, func(t *testing.T) {
			store, _, e := checkinOutcomeFixture(t)
			ctx := context.Background()
			api, ok := store.(checkinClaimStore)
			if !ok {
				t.Fatal("missing restart recovery")
			}
			if _, err := store.(outcomeSQL).ExecContext(ctx, `UPDATE checkin_attempts SET status=?,task_id=?`, status, e.Task.ID); err != nil {
				t.Fatal(err)
			}
			if err := api.RecoverSiteCheckins(ctx, 3000); err != nil {
				t.Fatal(err)
			}
			attempts, err := store.ListCheckinAttempts(ctx, e.SiteAccountID, 10)
			if err != nil || len(attempts) != 1 || attempts[0].Status != "unknown" || attempts[0].FinishedAt != 3000 {
				t.Fatalf("restart did not preserve unknown: %+v %v", attempts, err)
			}
			task, err := store.GetSiteTask(ctx, e.Task.ID)
			if err != nil || task.Status != "unknown" || task.Error != "checkin_outcome_unknown" {
				t.Fatalf("task has no safe next step: %+v %v", task, err)
			}
			run, err := store.GetCheckinRun(ctx, e.Checkin.RunID)
			if err != nil || run.Status != "unknown" || run.FinishedAt != 3000 {
				t.Fatalf("run left active: %+v %v", run, err)
			}
		})
	}
}

func TestR07PrimaryCheckinBalanceCompletionCannotEraseTheConfirmedFact(t *testing.T) {
	store, api, fact := checkinOutcomeFixture(t)
	ctx := context.Background()
	fact.Task.Status, fact.Task.Error = "partial", "checkin_balance_pending"
	if err := api.ApplySiteOutcome(ctx, fact); err != nil {
		t.Fatal(err)
	}
	after := 12.5
	complete := fact
	complete.ID, complete.Kind, complete.OccurredAt = "balance:checkin:1:1", "balance", 3000
	complete.Balance, complete.Currency, complete.Checkin = &after, "CNY", nil
	complete.CheckinBalance = &model.SiteOutcomeCheckinBalance{AttemptID: fact.Checkin.AttemptID, RunID: fact.Checkin.RunID, AttemptNo: 1, BalanceAfter: after, Currency: "CNY"}
	complete.Task = &model.SiteOutcomeTask{ID: fact.Task.ID, Status: "success", ResultRef: "checkin_run:1", ProgressJSON: `{"completed":1,"total":1}`}
	db := store.(outcomeSQL)
	if _, err := db.ExecContext(ctx, `CREATE TRIGGER fail_balance BEFORE INSERT ON site_account_balance_snapshots BEGIN SELECT RAISE(ABORT,'balance snapshot unavailable'); END`); err != nil {
		t.Fatal(err)
	}
	if err := api.ApplySiteOutcome(ctx, complete); err == nil {
		t.Fatal("balance write failure was reported successful")
	}
	task, err := store.GetSiteTask(ctx, fact.Task.ID)
	if err != nil || task.Status != "partial" || task.Error != "checkin_balance_pending" {
		t.Fatalf("confirmed fact lost while balance failed: %+v %v", task, err)
	}
	attempts, err := store.ListCheckinAttempts(ctx, fact.SiteAccountID, 10)
	if err != nil || len(attempts) != 1 || attempts[0].Status != "success" || attempts[0].BalanceAfter != nil {
		t.Fatalf("balance failure overwrote fact: %+v %v", attempts, err)
	}
	if _, err := db.ExecContext(ctx, `DROP TRIGGER fail_balance`); err != nil {
		t.Fatal(err)
	}
	if err := api.ApplySiteOutcome(ctx, complete); err != nil {
		t.Fatal(err)
	}
	attempts, err = store.ListCheckinAttempts(ctx, fact.SiteAccountID, 10)
	if err != nil || len(attempts) != 1 || attempts[0].Status != "success" || attempts[0].BalanceAfter == nil || *attempts[0].BalanceAfter != 12.5 {
		t.Fatalf("balance completion did not enrich fact: %+v %v", attempts, err)
	}
	task, err = store.GetSiteTask(ctx, fact.Task.ID)
	if err != nil || task.Status != "success" {
		t.Fatalf("complete task missing: %+v %v", task, err)
	}
}

func TestR07PrimaryRefreshWithoutBalancePreservesPreviousObservation(t *testing.T) {
	store, api, e, _ := siteOutcomeFixture(t)
	ctx := context.Background()
	if err := api.ApplySiteOutcome(ctx, e); err != nil {
		t.Fatal(err)
	}
	e.ID, e.Kind, e.OccurredAt, e.Balance, e.Currency, e.Task = "refresh:failed", "refresh", 3000, nil, "", nil
	e.Refresh = &model.SiteOutcomeRefresh{Status: "failed", AccountStatus: "error", Error: "provider_timeout"}
	if err := api.ApplySiteOutcome(ctx, e); err != nil {
		t.Fatal(err)
	}
	account, err := store.GetSiteAccount(ctx, e.SiteAccountID)
	if err != nil || account.Balance == nil || *account.Balance != 77.25 || account.BalanceUpdatedAt != 2000 || account.LastRefreshStatus != "failed" || account.LastRefreshAt != 3000 || account.ConsecutiveFailures != 1 {
		t.Fatalf("failed read corrupted observation: %+v %v", account, err)
	}
	e.ID, e.OccurredAt = "refresh:healthy", 4000
	e.Refresh = &model.SiteOutcomeRefresh{Status: "success", AccountStatus: "healthy"}
	if err := api.ApplySiteOutcome(ctx, e); err != nil {
		t.Fatal(err)
	}
	account, err = store.GetSiteAccount(ctx, e.SiteAccountID)
	if err != nil || account.Balance == nil || *account.Balance != 77.25 || account.BalanceUpdatedAt != 2000 || account.LastRefreshAt != 4000 || account.ConsecutiveFailures != 0 {
		t.Fatalf("no-balance success fabricated or lost balance: %+v %v", account, err)
	}
}

func TestR07UnknownDecisionRetainsTaskIdentityAndCommitsAuditWithFact(t *testing.T) {
	store, api, e := checkinOutcomeFixture(t)
	ctx := context.Background()
	db := store.(outcomeSQL)
	if _, err := db.ExecContext(ctx, `UPDATE checkin_attempts SET status='unknown',task_id=? WHERE id=?`, e.Task.ID, e.Checkin.AttemptID); err != nil {
		t.Fatal(err)
	}
	rows, err := store.ListCheckinAttempts(ctx, e.SiteAccountID, 10)
	if err != nil || len(rows) != 1 || rows[0].TaskID != e.Task.ID {
		t.Fatalf("unknown attempt lost original task identity: %+v %v", rows, err)
	}
	e.ID = "decision:1:1:checked"
	e.Checkin.Status = "already_checked"
	e.Decision = &model.SiteOutcomeDecision{Source: "operator"}
	if _, err := db.ExecContext(ctx, `CREATE TRIGGER fail_decision BEFORE INSERT ON site_checkin_decisions BEGIN SELECT RAISE(ABORT,'decision write failed'); END`); err != nil {
		t.Fatal(err)
	}
	if err := api.ApplySiteOutcome(ctx, e); err == nil {
		t.Fatal("unrecorded manual decision settled a checkin")
	}
	rows, err = store.ListCheckinAttempts(ctx, e.SiteAccountID, 10)
	if err != nil || rows[0].Status != "unknown" {
		t.Fatal("failed decision leaked a success")
	}
	if _, err := db.ExecContext(ctx, `DROP TRIGGER fail_decision`); err != nil {
		t.Fatal(err)
	}
	if err := api.ApplySiteOutcome(ctx, e); err != nil {
		t.Fatal(err)
	}
	if err := api.ApplySiteOutcome(ctx, e); err != nil {
		t.Fatal(err)
	}
	var count int
	var source string
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*),MIN(source) FROM site_checkin_decisions`).Scan(&count, &source); err != nil || count != 1 || source != "operator" {
		t.Fatalf("manual audit missing or duplicated: %d %s %v", count, source, err)
	}
	task, err := store.GetSiteTask(ctx, e.Task.ID)
	if err != nil || task.Status != "success" {
		t.Fatalf("original task not reconciled: %+v %v", task, err)
	}
}
