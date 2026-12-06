package app

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/storage"
)

type scopedBalanceStore struct {
	storage.Store
	reads int
	fail  bool
}

func (s *scopedBalanceStore) ListSiteAccountDailyBalances(context.Context, string, string) ([]*model.SiteAccountDailyBalance, error) {
	s.reads++
	return nil, nil
}

func (s *scopedBalanceStore) ListSiteAccountBalanceSamples(context.Context, string, string) ([]*model.SiteAccountDailyBalance, error) {
	s.reads++
	if s.fail {
		return nil, errors.New("synthetic read failure")
	}
	day := time.Now().In(dailyBalanceLocation()).Format("2006-01-02")
	return []*model.SiteAccountDailyBalance{
		intervalObservation(day, 8, 777, "USD", 100),
		intervalObservation(day, 9, 777, "USD", 105),
	}, nil
}

func TestStatsBalanceReadErrorIsNotReportedAsNoSamples(t *testing.T) {
	server, store, cleanup := setupAdminTestServer(t)
	defer cleanup()
	server.store = &scopedBalanceStore{Store: store, fail: true}
	c, w := newTestContext(t, newRequest(http.MethodGet, "/admin/stats?range=today", nil))
	server.HandleStats(c)
	data := mustParseAPIResponse[map[string]any](t, w.Body.Bytes()).Data
	if w.Code != http.StatusOK || data["balance_history_status"] != "unavailable" {
		t.Fatalf("history read failure is indistinguishable from empty: status=%d metadata=%v", w.Code, data["balance_history_status"])
	}
}

func TestStatsBalanceHistoryIsAdminOnly(t *testing.T) {
	server, store, cleanup := setupAdminTestServer(t)
	defer cleanup()
	balances := &scopedBalanceStore{Store: store}
	server.store = balances
	tokenContext, tokenResponse := newTestContext(t, newRequest(http.MethodGet, "/dashboard/stats?range=today", nil))
	tokenContext.Set(webIdentityContextKey, WebIdentity{Role: model.WebRoleAPIToken, AuthTokenID: 42})
	server.HandleStats(tokenContext)
	if tokenResponse.Code != http.StatusOK {
		t.Fatalf("token stats status=%d", tokenResponse.Code)
	}
	tokenData := mustParseAPIResponse[map[string]any](t, tokenResponse.Body.Bytes()).Data
	for _, key := range []string{"balance_history", "balance_as_of_day", "balance_schedule", "balance_history_status"} {
		if _, leaked := tokenData[key]; leaked {
			t.Errorf("token stats exposed administrator field %s", key)
		}
	}
	if balances.reads != 0 {
		t.Errorf("token stats read global upstream balances %d times", balances.reads)
	}
	adminContext, adminResponse := newTestContext(t, newRequest(http.MethodGet, "/admin/stats?range=today", nil))
	server.HandleStats(adminContext)
	adminData := mustParseAPIResponse[struct {
		History  []model.SiteBalanceHistoryPoint `json:"balance_history"`
		Schedule map[string]any                  `json:"balance_schedule"`
	}](t, adminResponse.Body.Bytes()).Data
	if adminResponse.Code != http.StatusOK || len(adminData.History) != 1 || adminData.History[0].DailyDelta == nil || *adminData.History[0].DailyDelta != 5 || adminData.Schedule == nil {
		t.Fatalf("administrator lost balance history: status=%d data=%+v", adminResponse.Code, adminData)
	}
}
