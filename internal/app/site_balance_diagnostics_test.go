package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
)

func failedBalanceObservation(day string, hour int, account int64, errorCode string) *model.SiteAccountDailyBalance {
	at, _ := time.ParseInLocation("2006-01-02", day, dailyBalanceLocation())
	at = at.Add(time.Duration(hour)*time.Hour + 5*time.Minute)
	return &model.SiteAccountDailyBalance{
		SiteAccountID: account,
		LocalDay:      day,
		Currency:      "USD",
		Status:        "failed",
		ErrorCode:     errorCode,
		ScheduledAt:   at.UnixMilli(),
		CollectedAt:   at.Add(time.Second).UnixMilli(),
	}
}

type balanceDiagnosticSettingsStore struct {
	*intervalHistoryStore
	settings map[string]string
}

func (s *balanceDiagnosticSettingsStore) ListAllSettings(context.Context) ([]*model.SystemSetting, error) {
	settings := make([]*model.SystemSetting, 0, len(s.settings))
	for key, value := range s.settings {
		settings = append(settings, &model.SystemSetting{Key: key, Value: value})
	}
	return settings, nil
}

func (s *balanceDiagnosticSettingsStore) BatchUpdateSettings(_ context.Context, updates map[string]string) error {
	if s.settings == nil {
		s.settings = make(map[string]string)
	}
	for key, value := range updates {
		s.settings[key] = value
	}
	return nil
}

func TestBalanceDiagnosticsExplainObservedIncreaseAndFailureReason(t *testing.T) {
	day := "2026-11-28"
	end := time.Date(2026, 11, 28, 23, 0, 0, 0, dailyBalanceLocation())
	rows := []*model.SiteAccountDailyBalance{
		intervalObservation(day, 8, 11, "USD", 100),
		intervalObservation(day, 9, 11, "USD", 105),
		failedBalanceObservation(day, 10, 12, "timeout"),
	}
	server := &Server{store: &intervalHistoryStore{samples: rows}}
	diagnostic, status := server.buildBalanceDiagnostics(context.Background(), end)
	if status != "ready" || diagnostic.HistoryStatus != "ready" {
		t.Fatalf("diagnostic status=%q history status=%q", status, diagnostic.HistoryStatus)
	}
	if len(diagnostic.History) != 1 {
		t.Fatalf("history points=%d, want 1", len(diagnostic.History))
	}
	point := diagnostic.History[0]
	if point.DailyDelta == nil || *point.DailyDelta != 5 || point.ComparisonStatus != "partial" || point.ChangeBasis != "first_sample" {
		t.Fatalf("observed change is not explainable: %+v", point)
	}
	if point.SuccessfulObservations != 2 || point.FailedObservations != 1 || len(point.ErrorCodes) != 1 || point.ErrorCodes[0].Code != "timeout" {
		t.Fatalf("failure and coverage summary missing: %+v", point)
	}
	if point.AccountSetHash == "" || point.ObservedSetHash == "" || point.AccountSetHash == point.ObservedSetHash {
		t.Fatalf("coverage digests must distinguish successful and observed accounts: %+v", point)
	}
	if point.FirstCollectedAt == 0 || point.LatestCollectedAt < point.FirstCollectedAt {
		t.Fatalf("actual collection times missing or out of order: %+v", point)
	}
	encoded, err := json.Marshal(diagnostic)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{`"site_id"`, `"site_account_id"`, `"label"`, `"base_url"`, `"credential"`} {
		if strings.Contains(string(encoded), forbidden) {
			t.Errorf("diagnostic exposed raw identity field %s", forbidden)
		}
	}
}

func TestBalanceDiagnosticsCoverageDigestChangesWithAccountSet(t *testing.T) {
	day := "2026-11-28"
	end := time.Date(2026, 11, 28, 23, 0, 0, 0, dailyBalanceLocation())
	firstServer := &Server{store: &intervalHistoryStore{samples: []*model.SiteAccountDailyBalance{
		intervalObservation(day, 8, 11, "USD", 100),
		intervalObservation(day, 8, 12, "USD", 20),
	}}}
	secondServer := &Server{store: &intervalHistoryStore{samples: []*model.SiteAccountDailyBalance{
		intervalObservation(day, 8, 11, "USD", 100),
		intervalObservation(day, 8, 13, "USD", 20),
	}}}
	first, firstStatus := firstServer.buildBalanceDiagnostics(context.Background(), end)
	second, secondStatus := secondServer.buildBalanceDiagnostics(context.Background(), end)
	if firstStatus != "ready" || secondStatus != "ready" || len(first.History) != 1 || len(second.History) != 1 {
		t.Fatalf("unexpected diagnostics: status=%q/%q points=%d/%d", firstStatus, secondStatus, len(first.History), len(second.History))
	}
	if first.History[0].AccountSetHash == second.History[0].AccountSetHash {
		t.Fatal("coverage digest must change when the observed account set changes")
	}
}

func TestBalanceDiagnosticsNilServerReturnsUnavailable(t *testing.T) {
	var server *Server
	result, status := server.buildBalanceDiagnostics(context.Background(), time.Now())
	if status != "unavailable" || result.HistoryStatus != status || result.History == nil || len(result.History) != 0 {
		t.Fatalf("unexpected unavailable diagnostics: %+v, status %q", result, status)
	}
}

func TestBalanceDiagnosticsReadFailureDoesNotInventHistory(t *testing.T) {
	end := time.Date(2026, 11, 28, 23, 0, 0, 0, dailyBalanceLocation())
	server := &Server{store: &intervalHistoryStore{sampleErr: errors.New("secret upstream detail")}}
	diagnostic, status := server.buildBalanceDiagnostics(context.Background(), end)
	if status != "unavailable" || diagnostic.HistoryStatus != "unavailable" || len(diagnostic.History) != 0 {
		t.Fatalf("read failure must not invent history: status=%q %+v", status, diagnostic)
	}
	encoded, err := json.Marshal(diagnostic)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "secret upstream detail") {
		t.Fatal("diagnostic leaked raw read error")
	}
}

func TestBalanceDiagnosticsSeparateCurrenciesAndShutdownGaps(t *testing.T) {
	end := time.Date(2026, 12, 10, 23, 0, 0, 0, dailyBalanceLocation())
	rows := []*model.SiteAccountDailyBalance{
		intervalObservation("2026-12-09", 8, 21, "USD", 40),
		intervalObservation("2026-12-10", 8, 21, "USD", 45),
		intervalObservation("2026-12-10", 9, 22, "CNY", 300),
	}
	server := &Server{store: &intervalHistoryStore{samples: rows}}
	diagnostic, status := server.buildBalanceDiagnostics(context.Background(), end)
	if status != "ready" || len(diagnostic.History) != 3 {
		t.Fatalf("status=%q history=%+v", status, diagnostic.History)
	}
	byCurrency := map[string]model.BalanceDiagnosticPoint{}
	for _, point := range diagnostic.History {
		if point.Day == "2026-12-10" {
			byCurrency[point.Currency] = point
		}
	}
	usd := byCurrency["USD"]
	if usd.Day != "2026-12-10" || usd.DailyDelta == nil || *usd.DailyDelta != 5 || usd.ComparisonStatus != "complete" {
		t.Fatalf("cross-day USD comparison missing: %+v", usd)
	}
	cny := byCurrency["CNY"]
	if cny.Day != "2026-12-10" || cny.DailyDelta != nil || cny.Accounts != 1 {
		t.Fatalf(" currencies must not be combined: %+v", cny)
	}
}

func TestBalanceDiagnosticsDisabledScheduleKeepsSavedHistory(t *testing.T) {
	day := "2026-12-10"
	end := time.Date(2026, 12, 10, 23, 0, 0, 0, dailyBalanceLocation())
	historyStore := &balanceDiagnosticSettingsStore{intervalHistoryStore: &intervalHistoryStore{samples: []*model.SiteAccountDailyBalance{
		intervalObservation(day, 8, 31, "USD", 11),
		intervalObservation(day, 9, 31, "USD", 13),
	}}}
	server := &Server{store: historyStore}
	server.siteControl = newSiteControlService(historyStore, context.Background(), &sync.WaitGroup{})
	server.siteControl.configService = NewConfigService(server.store)
	_ = server.siteControl.configService.BatchUpdateSettings(context.Background(), map[string]string{"site_daily_balance_enabled": "false", "site_balance_sample_interval_minutes": "1440"})
	_ = server.siteControl.configService.LoadDefaults(context.Background())
	diagnostic, status := server.buildBalanceDiagnostics(context.Background(), end)
	if status != "ready" || diagnostic.Schedule.Enabled || diagnostic.Schedule.IntervalMinute != 1440 || len(diagnostic.History) != 1 {
		t.Fatalf("disabled schedule must not erase saved history: %+v", diagnostic)
	}
}

func TestBalanceDiagnosticsHandlerDeniesTokenIdentity(t *testing.T) {
	server, _, cleanup := setupAdminTestServer(t)
	defer cleanup()

	tokenContext, tokenResponse := newTestContext(t, newRequest(http.MethodGet, "/admin/balance-diagnostics", nil))
	tokenContext.Set(webIdentityContextKey, WebIdentity{Role: model.WebRoleAPIToken, AuthTokenID: 42})
	server.HandleBalanceDiagnostics(tokenContext)
	if tokenResponse.Code != http.StatusForbidden {
		t.Fatalf("token identity status=%d, want 403", tokenResponse.Code)
	}

	adminContext, adminResponse := newTestContext(t, newRequest(http.MethodGet, "/admin/balance-diagnostics", nil))
	server.HandleBalanceDiagnostics(adminContext)
	if adminResponse.Code != http.StatusOK {
		t.Fatalf("admin identity status=%d, want 200", adminResponse.Code)
	}
	data := mustParseAPIResponse[map[string]any](t, adminResponse.Body.Bytes()).Data
	for _, key := range []string{"generated_at", "business_day", "schedule", "history_status", "history"} {
		if _, ok := data[key]; !ok {
			t.Errorf("diagnostic response missing %s", key)
		}
	}
}
