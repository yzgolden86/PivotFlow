package app

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/site/provider"
	"github.com/yzgolden86/PivotFlow/internal/storage"
)

type r07StatusCheckinAdapter struct {
	r07UncertainCheckinAdapter
	checked   bool
	statusErr error
	reads     int
}

func (a *r07StatusCheckinAdapter) CheckedInToday(context.Context, provider.AccountRequest) (bool, error) {
	a.reads++
	return a.checked, a.statusErr
}

func TestR07CheckinRecoveryUsesReadOrExplicitConfirmationWithoutAnotherPOST(t *testing.T) {
	for _, mode := range []string{"confirmed", "unconfirmed", "read_checked", "read_unchecked", "read_failure", "stale_generation", "write_failure"} {
		t.Run(mode, func(t *testing.T) {
			adapter := &r07StatusCheckinAdapter{checked: mode == "read_checked"}
			if mode == "read_failure" {
				adapter.statusErr = &provider.Error{Code: provider.CodeTimeout}
			}
			service, site, account := newSiteRefreshTestService(t, adapter)
			task := runCheckinTask(t, service, site, account)
			attempts, err := service.store.ListCheckinAttempts(context.Background(), account.ID, 10)
			if err != nil || len(attempts) != 1 || attempts[0].Status != "unknown" {
				t.Fatalf("unknown prerequisite: %+v %v", attempts, err)
			}
			attempt := attempts[0]
			router := gin.New()
			router.POST("/accounts/:id/checkin-recovery", service.handleCheckinRecovery)
			action := "confirm_checked"
			confirmed := true
			no := attempt.AttemptNo
			if strings.HasPrefix(mode, "read_") {
				action = "recheck"
			}
			if mode == "unconfirmed" {
				confirmed = false
			}
			if mode == "stale_generation" {
				no++
			}
			if mode == "write_failure" {
				if _, err := service.store.(r07SQL).ExecContext(context.Background(), `CREATE TRIGGER r07_decision_fail BEFORE INSERT ON site_checkin_decisions BEGIN SELECT RAISE(ABORT,'audit unavailable'); END`); err != nil {
					t.Fatal(err)
				}
			}
			payload := fmt.Sprintf(`{"attempt_id":%d,"attempt_no":%d,"action":%q,"confirmed":%t}`, attempt.ID, no, action, confirmed)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodPost, fmt.Sprintf("/accounts/%d/checkin-recovery", account.ID), strings.NewReader(payload)))
			want := 200
			switch mode {
			case "unconfirmed":
				want = 400
			case "stale_generation":
				want = 409
			case "read_failure", "write_failure":
				want = 503
			}
			if w.Code != want {
				t.Fatalf("response=%d want=%d: %s", w.Code, want, w.Body)
			}
			original, err := service.store.GetSiteTask(context.Background(), task.ID)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "confirmed" || mode == "read_checked" {
				if original.Status != "success" {
					t.Fatalf("confirmed task unresolved: %+v", original)
				}
				// Idempotent retry after a lost HTTP response.
				repeat := httptest.NewRecorder()
				router.ServeHTTP(repeat, httptest.NewRequest(http.MethodPost, fmt.Sprintf("/accounts/%d/checkin-recovery", account.ID), strings.NewReader(payload)))
				if repeat.Code != 200 {
					t.Fatalf("repeated decision=%d %s", repeat.Code, repeat.Body)
				}
			} else if original.Status != "unknown" {
				t.Fatalf("unconfirmed status invented a result: %+v", original)
			}
			if adapter.checkins.Load() != 1 {
				t.Fatalf("recovery repeated POST: %d", adapter.checkins.Load())
			}
			if mode == "read_checked" || mode == "read_unchecked" || mode == "read_failure" {
				if adapter.reads != 1 {
					t.Fatalf("status GET count=%d", adapter.reads)
				}
			} else if adapter.reads != 0 {
				t.Fatal("manual confirm performed upstream call")
			}
			if mode == "write_failure" {
				if _, err := service.store.(r07SQL).ExecContext(context.Background(), `DROP TRIGGER r07_decision_fail`); err != nil {
					t.Fatal(err)
				}
				retry := httptest.NewRecorder()
				router.ServeHTTP(retry, httptest.NewRequest(http.MethodPost, fmt.Sprintf("/accounts/%d/checkin-recovery", account.ID), strings.NewReader(payload)))
				if retry.Code != http.StatusOK {
					t.Fatalf("retry after decision write failure=%d %s", retry.Code, retry.Body)
				}
				recovered, err := service.store.GetSiteTask(context.Background(), task.ID)
				if err != nil || recovered.Status != "success" {
					t.Fatalf("decision not recovered: %+v %v", recovered, err)
				}
			}
		})
	}
}

type r07RecoveryRaceStore struct {
	storage.Store
	entered chan<- struct{}
	release <-chan struct{}
}

func (s *r07RecoveryRaceStore) GetCheckinAttempt(ctx context.Context, id int64) (*model.CheckinAttempt, error) {
	attempt, err := s.Store.GetCheckinAttempt(ctx, id)
	if err != nil {
		return nil, err
	}
	select {
	case s.entered <- struct{}{}:
	default:
	}
	select {
	case <-s.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return attempt, nil
}

func TestR07ConcurrentCheckinRecoveryCannotPoisonOutcomeAdmission(t *testing.T) {
	adapter := &r07StatusCheckinAdapter{checked: true}
	service, site, account := newSiteRefreshTestService(t, adapter)
	task := runCheckinTask(t, service, site, account)
	attempts, err := service.store.ListCheckinAttempts(context.Background(), account.ID, 10)
	if err != nil || len(attempts) != 1 || attempts[0].Status != "unknown" {
		t.Fatalf("unknown prerequisite: %+v %v", attempts, err)
	}
	attempt := attempts[0]

	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	store := &r07RecoveryRaceStore{Store: service.store, entered: entered, release: release}
	service.store = store
	service.outcomes.store = store

	router := gin.New()
	router.POST("/accounts/:id/checkin-recovery", service.handleCheckinRecovery)
	payloads := []string{
		fmt.Sprintf(`{"attempt_id":%d,"attempt_no":%d,"action":"confirm_checked","confirmed":true}`, attempt.ID, attempt.AttemptNo),
		fmt.Sprintf(`{"attempt_id":%d,"attempt_no":%d,"action":"recheck","confirmed":false}`, attempt.ID, attempt.AttemptNo),
	}
	start := make(chan struct{})
	results := make(chan int, len(payloads))
	for _, payload := range payloads {
		payload := payload
		go func() {
			<-start
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodPost, fmt.Sprintf("/accounts/%d/checkin-recovery", account.ID), strings.NewReader(payload)))
			results <- w.Code
		}()
	}
	close(start)
	for range payloads {
		select {
		case <-entered:
		case <-time.After(3 * time.Second):
			t.Fatal("concurrent recovery calls did not both read the unknown attempt")
		}
	}
	close(release)

	successes := 0
	for range payloads {
		code := <-results
		switch code {
		case http.StatusOK:
			successes++
		case http.StatusConflict, http.StatusServiceUnavailable:
		default:
			t.Fatalf("unexpected recovery response=%d", code)
		}
	}
	if successes != 1 {
		t.Fatalf("successful recovery requests=%d, want exactly 1", successes)
	}
	if err := service.outcomes.ready(context.Background()); err != nil {
		t.Fatalf("concurrent recovery poisoned site outcome admission: %v", err)
	}
	resolved, err := service.store.GetSiteTask(context.Background(), task.ID)
	if err != nil || resolved.Status != model.SiteTaskStatusSuccess {
		t.Fatalf("resolved task=%+v err=%v", resolved, err)
	}
	if adapter.checkins.Load() != 1 {
		t.Fatalf("recovery changed the original POST count: %d", adapter.checkins.Load())
	}
}

func TestR07RecoveryClaimWithoutJournalEventIsReplayedOnRestart(t *testing.T) {
	adapter := &r07StatusCheckinAdapter{checked: true}
	service, site, account := newSiteRefreshTestService(t, adapter)
	task := runCheckinTask(t, service, site, account)
	attempts, err := service.store.ListCheckinAttempts(context.Background(), account.ID, 10)
	if err != nil || len(attempts) != 1 || attempts[0].Status != "unknown" {
		t.Fatalf("unknown prerequisite: %+v %v", attempts, err)
	}
	attempt := attempts[0]

	// The durable claim commits, then journal append fails: a real crash window
	// leaves no event for the normal journal replay to find.
	claim, err := service.store.ClaimSiteCheckinRecovery(context.Background(), attempt.ID, attempt.AttemptNo, account.ID, attempt.LocalDay, "operator", time.Now().UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	eventID := fmt.Sprintf("decision:%d:%d:%s", claim.AttemptID, claim.AttemptNo, claim.Source)
	receipt, err := service.store.GetSiteOutcomeReceipt(context.Background(), eventID)
	if err != nil || receipt != nil {
		t.Fatalf("crash window already applied: %+v %v", receipt, err)
	}

	// A fresh service models the restarted process. It must rediscover the
	// decision from primary storage, without reading or POSTing upstream.
	journal := &r07OutcomeFaultJournal{siteOutcomeJournal: service.outcomes.journal, fail: false}
	restarted := newSiteOutcomeService(service.store, journal)
	restarted.startupPending = false
	if err := restarted.bootstrap(context.Background()); err != nil {
		t.Fatalf("startup could not replay the durable claim: %v", err)
	}
	recovered, err := service.store.GetSiteTask(context.Background(), task.ID)
	if err != nil || recovered.Status != model.SiteTaskStatusSuccess {
		t.Fatalf("recovered task=%+v err=%v", recovered, err)
	}
	receipt, err = service.store.GetSiteOutcomeReceipt(context.Background(), eventID)
	if err != nil || receipt == nil {
		t.Fatalf("replayed decision has no receipt: %+v %v", receipt, err)
	}
	if adapter.checkins.Load() != 1 || adapter.reads != 0 {
		t.Fatalf("startup replay touched upstream: posts=%d reads=%d", adapter.checkins.Load(), adapter.reads)
	}
	// Repeated startup must stay idempotent.
	if err := restarted.bootstrap(context.Background()); err != nil {
		t.Fatalf("second startup replay failed: %v", err)
	}
	recovered, err = service.store.GetSiteTask(context.Background(), task.ID)
	if err != nil || recovered.Status != model.SiteTaskStatusSuccess {
		t.Fatalf("second boot changed the task: %+v %v", recovered, err)
	}
}

func TestR07StaleOwnerCannotSettleCurrentCheckinAfterPreparedTakeover(t *testing.T) {
	adapter := &r07StatusCheckinAdapter{checked: true}
	service, site, account := newSiteRefreshTestService(t, adapter)
	ctx := context.Background()
	oldTask := newSiteTask("checkin", site.ID, account.ID, 1)
	newTask := newSiteTask("checkin", site.ID, account.ID, 2)
	for _, task := range []*model.SiteTask{oldTask, newTask} {
		task.Status = model.SiteTaskStatusRunning
		if err := service.store.CreateSiteTask(ctx, task); err != nil {
			t.Fatal(err)
		}
	}
	oldRun, oldAttempt, err := service.store.BeginSiteCheckin(ctx,
		&model.CheckinRun{Trigger: "manual", LocalDay: time.Now().Format("2006-01-02"), Timezone: "Asia/Shanghai", Status: "running", Total: 1},
		&model.CheckinAttempt{SiteAccountID: account.ID, ProviderID: adapter.ID(), LocalDay: time.Now().Format("2006-01-02"), TriggerScope: "manual:stale", Status: "prepared"}, oldTask.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, newAttempt, err := service.store.BeginSiteCheckin(ctx,
		&model.CheckinRun{Trigger: "schedule", LocalDay: time.Now().Format("2006-01-02"), Timezone: "Asia/Shanghai", Status: "running", Total: 1},
		&model.CheckinAttempt{SiteAccountID: account.ID, ProviderID: adapter.ID(), LocalDay: time.Now().Format("2006-01-02"), TriggerScope: "daily", Status: "prepared"}, newTask.ID)
	if err != nil {
		t.Fatal(err)
	}
	if sent, err := service.store.MarkSiteCheckinSent(ctx, oldAttempt.ID, oldAttempt.AttemptNo, oldTask.ID, time.Now().UnixMilli()); err != nil || sent {
		t.Fatalf("superseded owner retained send rights: sent=%v err=%v", sent, err)
	}
	if sent, err := service.store.MarkSiteCheckinSent(ctx, newAttempt.ID, newAttempt.AttemptNo, newTask.ID, time.Now().UnixMilli()); err != nil || !sent {
		t.Fatalf("current owner lost send rights: sent=%v err=%v", sent, err)
	}
	stale := model.SiteOutcome{ID: "checkin:stale", Kind: "checkin", SiteID: site.ID, SiteAccountID: account.ID,
		LocalDay: time.Now().Format("2006-01-02"), OccurredAt: time.Now().UnixMilli(),
		Checkin: &model.SiteOutcomeCheckin{AttemptID: oldAttempt.ID, RunID: oldRun.ID, AttemptNo: oldAttempt.AttemptNo, Status: provider.CheckinSuccess},
		Task:    outcomeTask(oldTask, model.SiteTaskStatusSuccess, "checkin_run:"+strconv.FormatInt(oldRun.ID, 10), "")}
	if err := service.outcomes.record(stale); err == nil {
		t.Fatal("late old-owner result settled a superseded generation")
	}
	current, err := service.store.GetSiteTask(ctx, newTask.ID)
	if err != nil || current.Status != model.SiteTaskStatusRunning {
		t.Fatalf("current task was poisoned by stale owner: %+v %v", current, err)
	}
	if adapter.checkins.Load() != 0 {
		t.Fatalf("stale owner replay performed %d check-in POSTs", adapter.checkins.Load())
	}
}

func TestR07HistoricalUnknownConfirmationResolvesTaskWithoutChangingToday(t *testing.T) {
	for _, action := range []string{"confirm_checked", "recheck"} {
		t.Run(action, func(t *testing.T) {
			adapter := &r07StatusCheckinAdapter{checked: true}
			service, site, account := newSiteRefreshTestService(t, adapter)
			task := runCheckinTask(t, service, site, account)
			attempts, err := service.store.ListCheckinAttempts(context.Background(), account.ID, 10)
			if err != nil || len(attempts) != 1 || attempts[0].Status != "unknown" {
				t.Fatalf("unknown prerequisite: %+v %v", attempts, err)
			}
			attempt := attempts[0]
			if _, err := service.store.(r07SQL).ExecContext(context.Background(), `UPDATE checkin_attempts SET local_day='2020-01-01' WHERE id=?`, attempt.ID); err != nil {
				t.Fatal(err)
			}
			router := gin.New()
			router.POST("/accounts/:id/checkin-recovery", service.handleCheckinRecovery)
			payload := fmt.Sprintf(`{"attempt_id":%d,"attempt_no":%d,"action":%q,"confirmed":true}`, attempt.ID, attempt.AttemptNo, action)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodPost, fmt.Sprintf("/accounts/%d/checkin-recovery", account.ID), strings.NewReader(payload)))
			if action == "recheck" {
				if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "checkin_status_wrong_day") {
					t.Fatalf("historical status read response=%d %s", w.Code, w.Body)
				}
			} else if w.Code != http.StatusOK {
				t.Fatalf("historical manual confirmation response=%d %s", w.Code, w.Body)
			}
			got, err := service.store.GetSiteTask(context.Background(), task.ID)
			wantTask := "unknown"
			if action == "confirm_checked" {
				wantTask = model.SiteTaskStatusSuccess
			}
			if err != nil || got.Status != wantTask {
				t.Fatalf("historical task=%+v err=%v want=%s", got, err, wantTask)
			}
			refreshedAccount, err := service.store.GetSiteAccount(context.Background(), account.ID)
			if err != nil || refreshedAccount.LastCheckinAt != 0 || refreshedAccount.LastCheckinStatus != "unknown" {
				t.Fatalf("historical confirmation changed today's account projection: %+v %v", refreshedAccount, err)
			}
			if adapter.reads != 0 || adapter.checkins.Load() != 1 {
				t.Fatalf("historical recovery performed upstream work reads=%d posts=%d", adapter.reads, adapter.checkins.Load())
			}
		})
	}
}

type r07SQL interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func TestR07UnknownTaskPayloadExplainsBusinessStateAndKeepsPrivateErrorsOut(t *testing.T) {
	service, site, account := newSiteRefreshTestService(t, &checkinMethodTestAdapter{})
	for _, code := range []string{"checkin_outcome_unknown", "site_outcome_pending", "site_outcome_unavailable"} {
		task := &model.SiteTask{ID: newSiteTaskID(), Kind: "checkin", SiteID: site.ID, SiteAccountID: account.ID, Status: "unknown", Error: code + ": synthetic-private-material", ProgressJSON: "{}"}
		payload := service.siteTaskPayload(context.Background(), task)
		if payload["error"] != code {
			t.Fatalf("business recovery step lost: %+v", payload)
		}
	}
}
