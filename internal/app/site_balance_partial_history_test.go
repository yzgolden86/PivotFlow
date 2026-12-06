package app

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/site/provider"
)

func balanceCoverage(t *testing.T, point model.SiteBalanceHistoryPoint) struct {
	Compared         int   `json:"compared_accounts"`
	Stale            int   `json:"stale_accounts"`
	ComparedAt       int64 `json:"compared_at"`
	OldestComparedAt int64 `json:"oldest_compared_at"`
} {
	t.Helper()
	encoded, err := json.Marshal(point)
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Compared         int   `json:"compared_accounts"`
		Stale            int   `json:"stale_accounts"`
		ComparedAt       int64 `json:"compared_at"`
		OldestComparedAt int64 `json:"oldest_compared_at"`
	}
	if err := json.Unmarshal(encoded, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestIntervalBalanceFiniteChangesDoNotRequireFiniteTotalBalance(t *testing.T) {
	points := intervalHistory(t,
		intervalObservation("2026-11-27", 23, 1, "USD", math.MaxFloat64),
		intervalObservation("2026-11-27", 23, 2, "USD", math.MaxFloat64),
		intervalObservation("2026-11-27", 23, 3, "USD", 1),
		intervalObservation("2026-11-28", 9, 1, "USD", math.MaxFloat64),
		intervalObservation("2026-11-28", 9, 2, "USD", math.MaxFloat64),
		intervalObservation("2026-11-28", 9, 3, "USD", 6))
	point := points[len(points)-1]
	if point.DailyDelta == nil || *point.DailyDelta != 5 || point.Balance != nil || point.ComparisonStatus != "complete" {
		t.Fatalf("unrepresentable total must not hide an independently finite +5: %+v", point)
	}
}

func TestIntervalBalanceFailedAccountKeepsMeasuredOtherChanges(t *testing.T) {
	failed := intervalObservation("2026-11-28", 10, 2, "USD", 0)
	failed.Status, failed.Balance, failed.ErrorCode = "failed", nil, provider.CodeExpired
	points := intervalHistory(t,
		intervalObservation("2026-11-27", 23, 1, "USD", 100),
		intervalObservation("2026-11-27", 23, 2, "USD", 50),
		intervalObservation("2026-11-28", 10, 1, "USD", 105), failed)
	point := points[len(points)-1]
	if point.ComparisonStatus != "partial" || point.DailyDelta == nil || *point.DailyDelta != 5 || point.Accounts != 2 {
		t.Fatalf("one expired account hid another account's measured +5: %+v", point)
	}
	if coverage := balanceCoverage(t, point); coverage.Compared != 1 {
		t.Fatalf("partial result must disclose one compared account, got %+v", coverage)
	}
}

func TestIntervalBalanceFindsLaterCommonFirstDayBaseline(t *testing.T) {
	points := intervalHistory(t,
		intervalObservation("2026-11-28", 8, 1, "USD", 100),
		intervalObservation("2026-11-28", 9, 1, "USD", 101),
		intervalObservation("2026-11-28", 9, 2, "USD", 50),
		intervalObservation("2026-11-28", 10, 1, "USD", 103),
		intervalObservation("2026-11-28", 10, 2, "USD", 51))
	if len(points) != 1 || points[0].DailyDelta == nil || *points[0].DailyDelta != 3 || points[0].ComparisonStatus != "partial" {
		t.Fatalf("09:05 common baseline to 10:05 must give +3: %+v", points)
	}
	if coverage := balanceCoverage(t, points[0]); coverage.Compared != 2 {
		t.Fatalf("lost comparison coverage: %+v", coverage)
	}
}

func TestIntervalBalanceLaterFailureRetainsAsOfMeasuredResult(t *testing.T) {
	lastGood := intervalObservation("2026-11-28", 9, 1, "USD", 105)
	failed := intervalObservation("2026-11-28", 10, 1, "USD", 0)
	failed.Status, failed.Balance, failed.ErrorCode = "failed", nil, provider.CodeTimeout
	points := intervalHistory(t, intervalObservation("2026-11-28", 8, 1, "USD", 100), lastGood, failed)
	if len(points) != 1 || points[0].DailyDelta == nil || *points[0].DailyDelta != 5 || points[0].ComparisonStatus != "partial" {
		t.Fatalf("failed read must not erase the measured +5: %+v", points)
	}
	coverage := balanceCoverage(t, points[0])
	if coverage.Stale != 1 || coverage.Compared != 1 || coverage.ComparedAt != lastGood.CollectedAt || points[0].UpdatedAt != failed.CollectedAt {
		t.Fatalf("retained value must distinguish success time and failed-attempt time: %+v point=%+v", coverage, points[0])
	}
}

func TestIntervalBalanceNewAccountDoesNotInventOpeningBalance(t *testing.T) {
	points := intervalHistory(t,
		intervalObservation("2026-11-28", 8, 1, "USD", 100),
		intervalObservation("2026-11-28", 9, 1, "USD", 105),
		intervalObservation("2026-11-28", 9, 2, "USD", 200))
	if len(points) != 1 || points[0].DailyDelta == nil || *points[0].DailyDelta != 5 || points[0].ComparisonStatus != "partial" {
		t.Fatalf("new account principal must not be treated as income or hide known change: %+v", points)
	}
	if coverage := balanceCoverage(t, points[0]); coverage.Compared != 1 || points[0].Accounts != 2 {
		t.Fatalf("new account without comparison must remain outside measured sum: %+v", coverage)
	}
}

func TestIntervalBalanceCurrencyChangeExcludesOnlyChangedAccount(t *testing.T) {
	points := intervalHistory(t,
		intervalObservation("2026-11-28", 8, 1, "USD", 100),
		intervalObservation("2026-11-28", 9, 1, "CNY", 700),
		intervalObservation("2026-11-28", 8, 2, "CNY", 20),
		intervalObservation("2026-11-28", 9, 2, "CNY", 23))
	if len(points) != 1 || points[0].Currency != "CNY" || points[0].DailyDelta == nil || *points[0].DailyDelta != 3 || points[0].ComparisonStatus != "partial" {
		t.Fatalf("currency-changing account must not contaminate valid CNY +3: %+v", points)
	}
}

func TestIntervalBalanceSampleOrderDoesNotChangePartialResult(t *testing.T) {
	rows := []*model.SiteAccountDailyBalance{
		intervalObservation("2026-11-28", 8, 1, "USD", 100),
		intervalObservation("2026-11-28", 9, 1, "USD", 102),
		intervalObservation("2026-11-28", 8, 2, "USD", 50),
		intervalObservation("2026-11-28", 9, 2, "USD", 54),
	}
	for _, order := range [][]int{{0, 1, 2, 3}, {3, 2, 1, 0}, {1, 3, 0, 2}} {
		points := intervalHistory(t, rows[order[0]], rows[order[1]], rows[order[2]], rows[order[3]])
		if len(points) != 1 || points[0].DailyDelta == nil || *points[0].DailyDelta != 6 || balanceCoverage(t, points[0]).Compared != 2 {
			t.Fatalf("row order changed observed +6: %+v", points)
		}
	}
}

func TestIntervalBalanceDisjointSlotsUseExplicitAccountIntervals(t *testing.T) {
	points := intervalHistory(t,
		intervalObservation("2026-11-28", 8, 1, "USD", 100),
		intervalObservation("2026-11-28", 9, 2, "USD", 50),
		intervalObservation("2026-11-28", 10, 1, "USD", 104),
		intervalObservation("2026-11-28", 10, 2, "USD", 52))
	if len(points) != 1 || points[0].DailyDelta == nil || *points[0].DailyDelta != 6 || points[0].ChangeBasis != "account_samples" || points[0].ComparisonStatus != "partial" {
		t.Fatalf("latest-only common slot must not erase two real account intervals: %+v", points)
	}
}

func TestIntervalBalanceMissingPriorMemberCannotBecomeComplete(t *testing.T) {
	points := intervalHistory(t,
		intervalObservation("2026-11-27", 23, 1, "USD", 100),
		intervalObservation("2026-11-27", 23, 2, "USD", 50),
		intervalObservation("2026-11-28", 9, 1, "USD", 105))
	point := points[len(points)-1]
	if point.DailyDelta == nil || *point.DailyDelta != 5 || point.Accounts != 2 || point.ComparedAccounts != 1 || point.ComparisonStatus != "partial" {
		t.Fatalf("missing member must qualify coverage without hiding measured +5: %+v", point)
	}
}

func TestIntervalBalancePreviousFailureUsesDatedSuccessfulBaseline(t *testing.T) {
	failed := intervalObservation("2026-11-27", 23, 1, "USD", 0)
	failed.Status, failed.Balance, failed.ErrorCode = "failed", nil, provider.CodeTimeout
	points := intervalHistory(t,
		intervalObservation("2026-11-27", 21, 1, "USD", 100),
		intervalObservation("2026-11-27", 22, 1, "USD", 102), failed,
		intervalObservation("2026-11-28", 9, 1, "USD", 105))
	point := points[len(points)-1]
	if point.DailyDelta == nil || *point.DailyDelta != 3 || point.ComparisonStatus != "partial" || point.StaleAccounts != 1 {
		t.Fatalf("previous failure must not invent zero or claim complete coverage: %+v", point)
	}
}
