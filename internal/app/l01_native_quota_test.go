package app

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/site/outcome"
	"github.com/yzgolden86/PivotFlow/internal/site/provider"
	"github.com/yzgolden86/PivotFlow/internal/storage"
)

func l01AppNativeFact(quantity int64) *model.SiteNativeQuota {
	return &model.SiteNativeQuota{Quantity: quantity, Unit: "quota", Source: "api_user_self.quota", Protocol: "newapi_self_quota_v1"}
}

type l01NativeAdapter struct {
	r07BalanceResultAdapter
	fact    *model.SiteNativeQuota
	err     error
	invalid bool
}

func (a *l01NativeAdapter) RefreshAccount(context.Context, provider.RefreshAccountRequest) (provider.AccountSnapshot, error) {
	balance := 77.25
	if a.invalid {
		balance = math.NaN()
	}
	return provider.AccountSnapshot{Status: model.SiteAccountStatusHealthy, Balance: &balance, Currency: "CNY", NativeQuota: a.fact}, a.err
}

func TestL01NativeQuotaRefreshPreservesFactsButNeverUsesFailedCandidates(t *testing.T) {
	adapter := &l01NativeAdapter{fact: l01AppNativeFact(0)}
	service, _, account := newSiteRefreshTestService(t, adapter)
	ctx := context.Background()
	first := runSiteRefreshTask(t, service, account.ID)
	if first.Status != "success" {
		t.Fatalf("first refresh: %+v", first)
	}
	known, err := service.store.GetSiteAccountNativeQuota(ctx, account.ID)
	if err != nil || known == nil || known.Fact == nil || known.Fact.Quantity != 0 {
		t.Fatalf("refresh did not persist explicit native zero: %+v %v", known, err)
	}
	adapter.fact, adapter.err = l01AppNativeFact(999), &provider.Error{Code: provider.CodeRequestFailed}
	failed := runSiteRefreshTask(t, service, account.ID)
	if failed.Status != "failed" {
		t.Fatalf("failed upstream candidate stalled outcome: %+v", failed)
	}
	after, err := service.store.GetSiteAccountNativeQuota(ctx, account.ID)
	if err != nil || after.Fact.Quantity != 0 || after.ObservedAt != known.ObservedAt || after.CheckedAt <= after.ObservedAt {
		t.Fatalf("failed candidate replaced or revalidated known fact: %+v %v", after, err)
	}
	adapter.err, adapter.invalid = nil, true
	if invalid := runSiteRefreshTask(t, service, account.ID); invalid.Status != "failed" {
		t.Fatalf("invalid balance leaked native candidate: %+v", invalid)
	}
	adapter.invalid, adapter.fact = false, nil
	if missing := runSiteRefreshTask(t, service, account.ID); missing.Status != "success" {
		t.Fatalf("missing optional quota broke legacy refresh: %+v", missing)
	}
	after, err = service.store.GetSiteAccountNativeQuota(ctx, account.ID)
	if err != nil || after.Fact.Quantity != 0 || after.ObservedAt != known.ObservedAt || after.CheckedAt <= known.CheckedAt {
		t.Fatalf("missing field erased fact: %+v %v", after, err)
	}
}

func TestL01NativeQuotaScheduledSamplesUseTheSameDurableFact(t *testing.T) {
	for _, interval := range []int{0, 60} {
		t.Run(map[int]string{0: "daily", 60: "interval"}[interval], func(t *testing.T) {
			adapter := &l01NativeAdapter{fact: l01AppNativeFact(-37)}
			service, site, account := newSiteRefreshTestService(t, adapter)
			service.runBalanceObservation(context.Background(), site, account, time.Now().In(dailyBalanceLocation()), interval)
			record, err := service.store.GetSiteAccountNativeQuota(context.Background(), account.ID)
			if err != nil || record == nil || record.Fact == nil || record.Fact.Quantity != -37 || record.ObservedAt != record.CheckedAt {
				t.Fatalf("scheduled sample lost original quota: %+v %v", record, err)
			}
		})
	}
}

func TestL01NativeQuotaKnownResultSurvivesJournalRestartAndAcknowledgementLoss(t *testing.T) {
	for _, mode := range []string{"primary_down_restart", "primary_commit_ack", "journal_ack"} {
		t.Run(mode, func(t *testing.T) {
			store, event, journal, path := r07ServiceOutcome(t)
			event.NativeQuota = l01AppNativeFact(1234567)
			fault := &r07OutcomeFaultStore{Store: store, down: mode == "primary_down_restart", loseCommit: mode == "primary_commit_ack"}
			wrapped := &r07OutcomeFaultJournal{siteOutcomeJournal: journal, loseAck: mode == "journal_ack"}
			recovery := newSiteOutcomeService(fault, wrapped)
			err := recovery.record(event)
			if mode == "primary_commit_ack" && err != nil {
				t.Fatal(err)
			}
			if mode != "primary_commit_ack" && err == nil {
				t.Fatal("unconfirmed result reported fully saved")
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
			if err := restarted.flush(context.Background()); err != nil {
				t.Fatal(err)
			}
			record, err := store.GetSiteAccountNativeQuota(context.Background(), event.SiteAccountID)
			if err != nil || record == nil || record.Fact == nil || record.Fact.Quantity != 1234567 || record.ObservedAt != event.OccurredAt {
				t.Fatalf("recovered receipt omitted native fact: %+v %v", record, err)
			}
			if count, err := reopened.Count(context.Background()); err != nil || count != 0 {
				t.Fatalf("journal not acknowledged: %d %v", count, err)
			}
		})
	}
}

type l01NativeReadStore struct {
	storage.Store
	record *model.SiteAccountNativeQuota
	err    error
}

func (s *l01NativeReadStore) GetSiteAccountNativeQuota(context.Context, int64) (*model.SiteAccountNativeQuota, error) {
	return s.record, s.err
}

func TestL01NativeQuotaCapabilitiesExplainFreshnessAndUnknownReset(t *testing.T) {
	fixture := newL01CapabilityFixture(t)
	site, account := fixture.createAccount(t, model.SitePlatformNewAPIFamily, model.CredentialTypeAccessToken, provider.Credentials{AccessToken: "synthetic"}, true, true, "", "")
	account.Timezone = "America/New_York"
	now := time.UnixMilli(1797000000000)
	originalStore := fixture.server.siteControl.store
	for _, testCase := range []struct {
		name, want string
		age        time.Duration
		checked    int64
		unknown    bool
		readError  bool
	}{
		{name: "current", want: "current", age: time.Hour},
		{name: "old", want: "stale", age: 24 * time.Hour},
		{name: "before_threshold", want: "current", age: 24*time.Hour - time.Millisecond},
		{name: "later_failed", want: "stale", age: time.Hour, checked: now.UnixMilli()},
		{name: "future", want: "stale", age: -time.Second},
		{name: "missing", want: "unknown", unknown: true},
		{name: "read_error", want: "unavailable", readError: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			observedAt := now.Add(-testCase.age).UnixMilli()
			record := &model.SiteAccountNativeQuota{Fact: l01AppNativeFact(0), ObservedAt: observedAt, CheckedAt: observedAt}
			if testCase.unknown {
				record = nil
			}
			if testCase.checked != 0 {
				record.CheckedAt = testCase.checked
			}
			var readErr error
			if testCase.readError {
				readErr = errors.New("private native SQL body")
			}
			service := fixture.server.siteControl
			service.store = &l01NativeReadStore{Store: originalStore, record: record, err: readErr}
			defer func() { service.store = originalStore }()
			payload, err := json.Marshal(service.buildAccountCapabilities(context.Background(), account, site, now))
			if err != nil {
				t.Fatal(err)
			}
			var data struct {
				NativeAsset struct {
					State      string `json:"state"`
					Quantity   *int64 `json:"quantity"`
					ObservedAt int64  `json:"observed_at"`
				} `json:"native_asset"`
				Reset struct {
					State         string `json:"state"`
					Source        string `json:"source"`
					LocalTimezone string `json:"local_timezone"`
				} `json:"checkin_reset"`
			}
			if err := json.Unmarshal(payload, &data); err != nil {
				t.Fatal(err)
			}
			if data.NativeAsset.State != testCase.want || data.Reset.State != "unknown" || data.Reset.Source != "unknown" || data.Reset.LocalTimezone != "America/New_York" {
				t.Fatalf("untrue asset/reset projection: %s", payload)
			}
			if !testCase.unknown && !testCase.readError && (data.NativeAsset.Quantity == nil || *data.NativeAsset.Quantity != 0 || data.NativeAsset.ObservedAt != observedAt) {
				t.Fatalf("known zero lost observation: %s", payload)
			}
		})
	}
}

func TestL01NativeQuotaCapabilitiesReadPersistedFactWithoutUpstreamOrSecrets(t *testing.T) {
	fixture := newL01CapabilityFixture(t)
	site, account := fixture.createAccount(t, model.SitePlatformNewAPIFamily, model.CredentialTypeAccessToken, provider.Credentials{AccessToken: "synthetic"}, true, true, "", "")
	event := model.SiteOutcome{ID: "refresh:native", Kind: "refresh", SiteID: site.ID, SiteAccountID: account.ID, OccurredAt: time.Now().UnixMilli(), LocalDay: "2026-12-11", Refresh: &model.SiteOutcomeRefresh{Status: "success", AccountStatus: "healthy"}, NativeQuota: l01AppNativeFact(1234567)}
	if err := fixture.server.store.ApplySiteOutcome(context.Background(), event); err != nil {
		t.Fatal(err)
	}
	response, _ := fixture.get(t, account.ID)
	var body struct {
		Data struct {
			NativeAsset struct {
				State    string `json:"state"`
				Quantity int64  `json:"quantity"`
			} `json:"native_asset"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if response.Code != 200 || body.Data.NativeAsset.State != "current" || body.Data.NativeAsset.Quantity != 1234567 {
		t.Fatalf("persisted fact not visible: %d %s", response.Code, response.Body)
	}
	for _, guard := range fixture.guards {
		if guard.calls.Load() != 0 {
			t.Fatal("read-only asset panel contacted provider")
		}
	}
}
