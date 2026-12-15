package app

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/site/provider"
	"github.com/yzgolden86/PivotFlow/internal/storage"
)

type r07UncertainCheckinAdapter struct {
	checkinMethodTestAdapter
}

func (a *r07UncertainCheckinAdapter) Checkin(context.Context, provider.AccountRequest) (provider.CheckinResult, error) {
	a.checkins.Add(1)
	return provider.CheckinResult{Status: provider.CheckinFailed, Message: "outcome could not be confirmed"},
		&provider.Error{Code: provider.CodeTimeout, Message: "synthetic response lost after request was sent"}
}

func TestR07UncertainCheckinPOSTIsNotRetriedInsideOneTask(t *testing.T) {
	adapter := &r07UncertainCheckinAdapter{}
	service, site, account := newSiteRefreshTestService(t, adapter)
	task := &model.SiteTask{ID: newSiteTaskID(), Kind: "checkin", Status: model.SiteTaskStatusRunning,
		SiteID: site.ID, SiteAccountID: account.ID, ProgressJSON: "{}"}
	if err := service.store.CreateSiteTask(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	service.checkinWithTrigger(context.Background(), task, account.ID, "manual", "manual:"+task.ID)
	if got := adapter.checkins.Load(); got != 1 {
		t.Fatalf("uncertain side-effecting check-in POSTs=%d, want exactly 1", got)
	}
}

func TestR07CheckinBusinessWriteFailureCannotReportTaskSuccess(t *testing.T) {
	for _, failure := range []string{"attempt", "run", "account", "snapshot", "task"} {
		t.Run(failure, func(t *testing.T) {
			adapter := &r07CheckinBalanceAdapter{}
			service, site, account := newSiteRefreshTestService(t, adapter)
			base := service.store
			adapter.afterPost = func() { r07InjectBusinessWriteFailure(t, base, failure) }
			task := &model.SiteTask{ID: newSiteTaskID(), Kind: "checkin", Status: model.SiteTaskStatusRunning,
				SiteID: site.ID, SiteAccountID: account.ID, ProgressJSON: "{}"}
			if err := base.CreateSiteTask(context.Background(), task); err != nil {
				t.Fatal(err)
			}
			service.checkinWithTrigger(context.Background(), task, account.ID, "manual", "manual:"+task.ID)
			storedTask, err := base.GetSiteTask(context.Background(), task.ID)
			if err != nil {
				t.Fatal(err)
			}
			payload := service.siteTaskPayload(context.Background(), storedTask)
			if payload["status"] == model.SiteTaskStatusSuccess {
				t.Fatalf("check-in task was externally reported successful after %s persistence failed: %+v", failure, payload)
			}
			if got := adapter.checkins.Load(); got != 1 {
				t.Fatalf("check-in POSTs=%d, want 1 despite %s write failure", got, failure)
			}
		})
	}
}

type r07BalanceResultAdapter struct {
	projectionTestAdapter
}

func (r07BalanceResultAdapter) Capabilities() provider.ProviderCapabilities {
	return provider.ProviderCapabilities{Balance: true, ServerCheckin: true}
}

func (r07BalanceResultAdapter) RefreshAccount(context.Context, provider.RefreshAccountRequest) (provider.AccountSnapshot, error) {
	balance := 77.25
	return provider.AccountSnapshot{Status: model.SiteAccountStatusHealthy, Balance: &balance, Currency: "CNY"}, nil
}

type r07CheckinBalanceAdapter struct {
	checkinMethodTestAdapter
	afterPost func()
}

func (*r07CheckinBalanceAdapter) RefreshAccount(context.Context, provider.RefreshAccountRequest) (provider.AccountSnapshot, error) {
	balance := 12.5
	return provider.AccountSnapshot{Status: model.SiteAccountStatusHealthy, Balance: &balance, Currency: "CNY"}, nil
}

func (a *r07CheckinBalanceAdapter) Checkin(context.Context, provider.AccountRequest) (provider.CheckinResult, error) {
	a.checkins.Add(1)
	if a.afterPost != nil {
		a.afterPost()
	}
	return provider.CheckinResult{Status: provider.CheckinSuccess, RewardText: "synthetic reward", Message: "synthetic success"}, nil
}

func TestR07BalanceResultWriteFailureCannotReportRefreshSuccess(t *testing.T) {
	for _, failure := range []string{"account", "snapshot"} {
		t.Run(failure, func(t *testing.T) {
			service, _, account := newSiteRefreshTestService(t, r07BalanceResultAdapter{})
			base := service.store
			r07InjectBusinessWriteFailure(t, base, failure)
			stored := runSiteRefreshTask(t, service, account.ID)
			if stored.Status == model.SiteTaskStatusSuccess {
				t.Fatalf("balance refresh task reported success after %s persistence failed", failure)
			}
		})
	}
}

func TestR07RestartedInFlightDailyCheckinIsNotAutomaticallyReplayed(t *testing.T) {
	adapter := &checkinMethodTestAdapter{}
	service, account := newCheckinRetryTestService(t, adapter)
	ctx := context.Background()
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	day := now.In(location).Format("2006-01-02")
	run, err := service.store.CreateCheckinRun(ctx, &model.CheckinRun{Trigger: "schedule", LocalDay: day,
		Timezone: location.String(), Status: model.SiteTaskStatusRunning, Total: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.store.CreateCheckinAttempt(ctx, &model.CheckinAttempt{RunID: run.ID, SiteAccountID: account.ID,
		ProviderID: model.SitePlatformNewAPIFamily, LocalDay: day, TriggerScope: "daily", Status: "in_flight", AttemptNo: 1,
		StartedAt: now.UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	service.runSchedule(ctx, now)
	if got := adapter.checkins.Load(); got != 0 {
		t.Fatalf("restart replayed an in-flight check-in %d times, want 0", got)
	}
}

// A per-call deadline makes a real HTTP retry observable independently of the task.
type r07DeadlineCheckinAdapter struct{ *provider.NewAPI }

func (a r07DeadlineCheckinAdapter) Checkin(ctx context.Context, req provider.AccountRequest) (provider.CheckinResult, error) {
	callCtx, cancel := context.WithTimeout(ctx, 1100*time.Millisecond)
	defer cancel()
	return a.NewAPI.Checkin(callCtx, req)
}

func TestR07RealHTTPResponseTimeoutSendsOnlyOnePOST(t *testing.T) {
	var posts atomic.Int32
	release := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/status":
			_, _ = w.Write([]byte(`{"success":true,"data":{"checkin_enabled":true}}`))
		case "/api/user/self":
			_, _ = w.Write([]byte(`{"success":true,"data":{"id":42,"quota":500000}}`))
		case "/api/user/checkin":
			if r.Method == http.MethodPost {
				posts.Add(1)
				_, _ = io.Copy(io.Discard, r.Body)
				select {
				case <-r.Context().Done():
				case <-release:
				}
				return
			}
			_, _ = w.Write([]byte(`{"success":true,"data":{"stats":{"checked_in_today":false}}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	defer close(release)
	adapter := r07DeadlineCheckinAdapter{provider.NewNewAPI(provider.ClientFactory{AllowPrivate: true})}
	service, account := newUpstreamCheckinService(t, adapter, model.SitePlatformNewAPIFamily, upstream.URL)
	site, err := service.store.GetSite(context.Background(), account.SiteID)
	if err != nil {
		t.Fatal(err)
	}
	task := runCheckinTask(t, service, site, account)
	if got := posts.Load(); got != 1 {
		t.Fatalf("real timed-out POST count=%d, want 1; task=%+v", got, task)
	}
	attempts, err := service.store.ListCheckinAttempts(context.Background(), account.ID, 10)
	if err != nil || len(attempts) != 1 || attempts[0].Status != "unknown" {
		t.Fatalf("sent but unconfirmed result must remain unknown: %+v %v", attempts, err)
	}
}

func TestR07ManualSuccessSettlesTheScheduledDay(t *testing.T) {
	adapter := &checkinMethodTestAdapter{}
	service, account := newCheckinRetryTestService(t, adapter)
	ctx := context.Background()
	task := newSiteTask("checkin", account.SiteID, account.ID, 1)
	if err := service.store.CreateSiteTask(ctx, task); err != nil {
		t.Fatal(err)
	}
	service.checkin(ctx, task, account.ID)
	service.runSchedule(ctx, time.Now())
	if got := adapter.checkins.Load(); got != 1 {
		t.Fatalf("manual success followed by scheduler sent %d POSTs, want 1", got)
	}
}

type r07CancelledPOSTAdapter struct{ checkinMethodTestAdapter }

func (a *r07CancelledPOSTAdapter) Checkin(ctx context.Context, _ provider.AccountRequest) (provider.CheckinResult, error) {
	a.checkins.Add(1)
	<-ctx.Done()
	return provider.CheckinResult{Status: provider.CheckinFailed}, ctx.Err()
}

func TestR07CancelAfterPOSTCannotBecomeSafeToRetry(t *testing.T) {
	adapter := &r07CancelledPOSTAdapter{}
	service, site, account := newSiteRefreshTestService(t, adapter)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	task := newSiteTask("checkin", site.ID, account.ID, 1)
	if err := service.store.CreateSiteTask(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	service.checkinWithTrigger(ctx, task, account.ID, "schedule", "daily")
	attempts, err := service.store.ListCheckinAttempts(context.Background(), account.ID, 10)
	if err != nil || len(attempts) != 1 || attempts[0].Status != "unknown" {
		t.Fatalf("cancelled after send must remain unknown: %+v %v", attempts, err)
	}
	if due, _ := checkinRetryDue(attempts[0], time.Now().Add(2*time.Hour)); due {
		t.Fatal("cancelled POST became eligible for automatic replay")
	}
}

type r07FactBeforeBalanceAdapter struct {
	checkinMethodTestAdapter
	reads          atomic.Int32
	service        *siteControlService
	accountID      int64
	factWasDurable bool
}

func (a *r07FactBeforeBalanceAdapter) RefreshAccount(ctx context.Context, _ provider.RefreshAccountRequest) (provider.AccountSnapshot, error) {
	if a.reads.Add(1) == 2 {
		attempts, err := a.service.store.ListCheckinAttempts(ctx, a.accountID, 10)
		a.factWasDurable = err == nil && len(attempts) == 1 && attempts[0].Status == provider.CheckinSuccess
		return provider.AccountSnapshot{}, &provider.Error{Code: provider.CodeRequestFailed}
	}
	return provider.AccountSnapshot{Status: model.SiteAccountStatusHealthy}, nil
}

func TestR07CheckinFactIsSavedBeforeTheOptionalBalanceRead(t *testing.T) {
	adapter := &r07FactBeforeBalanceAdapter{}
	service, site, account := newSiteRefreshTestService(t, adapter)
	adapter.service, adapter.accountID = service, account.ID
	task := runCheckinTask(t, service, site, account)
	if !adapter.factWasDurable {
		t.Fatal("confirmed check-in remained only in memory when the optional balance read started")
	}
	if task.Status != model.SiteTaskStatusPartial {
		t.Fatalf("saved check-in with failed balance refresh status=%s, want partial", task.Status)
	}
}

func r07InjectBusinessWriteFailure(t *testing.T, store storage.Store, kind string) {
	t.Helper()
	table, operation, when := "", "UPDATE", ""
	switch kind {
	case "attempt":
		table = "checkin_attempts"
		when = " WHEN NEW.status NOT IN ('prepared','in_flight')"
	case "run":
		table = "checkin_runs"
	case "account":
		table = "site_accounts"
		when = " WHEN NEW.last_checkin_status <> OLD.last_checkin_status OR NEW.balance_updated_at <> OLD.balance_updated_at"
	case "snapshot":
		table, operation = "site_account_balance_snapshots", "INSERT"
	case "task":
		table = "site_tasks"
		when = " WHEN NEW.status IN ('success','partial','unknown','failed')"
	default:
		t.Fatalf("unknown failure %s", kind)
	}
	db, ok := store.(interface {
		ExecContext(context.Context, string, ...any) (sql.Result, error)
	})
	if !ok {
		t.Fatal("real SQLite fixture required")
	}
	statement := fmt.Sprintf("CREATE TRIGGER r07_fail_%s BEFORE %s ON %s%s BEGIN SELECT RAISE(ABORT,'injected business write failure'); END", kind, operation, table, when)
	if _, err := db.ExecContext(context.Background(), statement); err != nil {
		t.Fatal(err)
	}
}

func TestR07ScheduledBalanceWriteFailureCannotReportSuccessAndReplaysWithoutRead(t *testing.T) {
	for _, interval := range []int{0, 60} {
		for _, table := range []string{"site_accounts", "sample", "site_tasks"} {
			t.Run(fmt.Sprintf("%d/%s", interval, table), func(t *testing.T) {
				value := 21.5
				adapter := &dailyBalanceTimingAdapter{dailyBalanceAdapter: &dailyBalanceAdapter{amount: &value}}
				service, account, now := dailyBalanceService(t, adapter)
				site, err := service.store.GetSite(context.Background(), account.SiteID)
				if err != nil {
					t.Fatal(err)
				}
				reads := 0
				target := table
				if target == "sample" {
					target = "site_account_daily_balances"
					if interval > 0 {
						target = "site_account_balance_samples"
					}
				}
				db := service.store.(interface {
					ExecContext(context.Context, string, ...any) (sql.Result, error)
				})
				adapter.refresh = func(context.Context, provider.RefreshAccountRequest) (provider.AccountSnapshot, error) {
					reads++
					if _, err := db.ExecContext(context.Background(), "CREATE TRIGGER r07_sample_failure BEFORE UPDATE ON "+target+" BEGIN SELECT RAISE(ABORT,'synthetic write failure'); END"); err != nil {
						return provider.AccountSnapshot{}, err
					}
					return provider.AccountSnapshot{Balance: &value, Currency: "USD", Status: "healthy"}, nil
				}
				service.runBalanceObservation(context.Background(), site, account, now.Truncate(time.Minute), interval)
				tasks, err := service.store.(rawQueryStore).QueryContext(context.Background(), `SELECT id FROM site_tasks`)
				if err != nil {
					t.Fatal(err)
				}
				if !tasks.Next() {
					_ = tasks.Close()
					t.Fatal("missing sample task")
				}
				var id string
				if err := tasks.Scan(&id); err != nil {
					t.Fatal(err)
				}
				_ = tasks.Close()
				task, err := service.store.GetSiteTask(context.Background(), id)
				if err != nil {
					t.Fatal(err)
				}
				if task.Status == "success" {
					t.Fatal("sample/latest/task write failure was reported fully successful")
				}
				if _, err := db.ExecContext(context.Background(), `DROP TRIGGER r07_sample_failure`); err != nil {
					t.Fatal(err)
				}
				if service.outcomes == nil {
					t.Fatal("scheduled observation has no durable recovery coordinator")
				}
				if err := service.outcomes.flush(context.Background()); err != nil {
					t.Fatal(err)
				}
				task, err = service.store.GetSiteTask(context.Background(), id)
				if err != nil || task.Status != "success" {
					t.Fatalf("known scheduled result not recovered: %+v %v", task, err)
				}
				latest, err := service.store.GetSiteAccount(context.Background(), account.ID)
				if err != nil || latest.Balance == nil || *latest.Balance != 21.5 || reads != 1 {
					t.Fatalf("recovery lost result or repeated GET: %+v reads=%d %v", latest, reads, err)
				}
			})
		}
	}
}
