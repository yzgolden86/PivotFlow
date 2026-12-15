package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/site/provider"
)

const balanceDiagnosticsVersion = "r09-balance-diagnostics-1"

type balanceDiagnosticIdentity struct {
	accountIDs []int64
}

func newBalanceDiagnosticIdentity() *balanceDiagnosticIdentity {
	return &balanceDiagnosticIdentity{accountIDs: make([]int64, 0)}
}

func (identity *balanceDiagnosticIdentity) hash(accountID int64) string {
	found := false
	for _, existing := range identity.accountIDs {
		if existing == accountID {
			found = true
			break
		}
	}
	if !found {
		identity.accountIDs = append(identity.accountIDs, accountID)
	}
	digest := sha256.Sum256([]byte("r09-site-account:" + strconv.FormatInt(accountID, 10)))
	return hex.EncodeToString(digest[:])
}

func balanceDiagnosticHashDigest(values []string) string {
	copied := append([]string(nil), values...)
	sort.Strings(copied)
	sum := sha256.Sum256([]byte(strings.Join(copied, ",")))
	return hex.EncodeToString(sum[:])
}

func (s *Server) buildBalanceDiagnostics(ctx context.Context, now time.Time) (model.BalanceDiagnostics, string) {
	location := dailyBalanceLocation()
	businessDay := now.In(location).Format("2006-01-02")
	result := model.BalanceDiagnostics{
		Version:     balanceDiagnosticsVersion,
		GeneratedAt: now.UnixMilli(),
		BusinessDay: businessDay,
		History:     make([]model.BalanceDiagnosticPoint, 0),
		FieldSemantics: map[string]string{
			"account_set_hash":  "stable digest of account IDs contributing a successful comparison",
			"observed_set_hash": "stable digest of all account IDs with an observation in the bucket",
			"history_status":    "ready, empty, partial_history or unavailable; never implies a missing zero",
			"daily_delta":       "measured net change only; no income or spend split is inferred",
		},
	}
	if s == nil {
		result.HistoryStatus = "unavailable"
		return result, result.HistoryStatus
	}
	enabled, scheduleTime, _ := s.siteControl.dailyBalanceSettings()
	result.Schedule = model.BalanceDiagnosticSchedule{
		Enabled:        enabled,
		Time:           scheduleTime,
		Timezone:       "Asia/Shanghai",
		IntervalMinute: s.siteControl.balanceSampleInterval(),
	}
	if s.store == nil {
		result.HistoryStatus = "unavailable"
		return result, result.HistoryStatus
	}
	points, status := s.readSiteBalanceHistory(ctx, now)
	result.HistoryStatus = status
	visibleStart := now.In(location).AddDate(0, 0, -13).Format("2006-01-02")
	visibleEnd := now.In(location).Format("2006-01-02")
	observations, observationErr := s.store.ListSiteAccountBalanceSamples(ctx, visibleStart, visibleEnd)
	if observationErr != nil {
		result.HistoryStatus = "unavailable"
		observations = nil
	}
	identity := newBalanceDiagnosticIdentity()
	for _, point := range points {
		since := point.UpdatedAt
		if point.ComparedAt > 0 && (since == 0 || point.ComparedAt < since) {
			since = point.ComparedAt
		}
		until := point.UpdatedAt
		if point.OldestComparedAt > 0 && point.OldestComparedAt < until {
			until = point.OldestComparedAt
		}
		comparisonHashes := make([]string, 0, point.ComparedAccounts)
		for index := 0; index < point.ComparedAccounts; index++ {
			comparisonHashes = append(comparisonHashes, identity.hash(int64(index+1)))
		}
		observedHashes := make([]string, 0, point.Accounts)
		for index := 0; index < point.Accounts; index++ {
			observedHashes = append(observedHashes, identity.hash(int64(index+1)))
		}
		diagnosticPoint := model.BalanceDiagnosticPoint{
			Day:               point.Day,
			Currency:          point.Currency,
			Balance:           point.Balance,
			DailyDelta:        point.DailyDelta,
			Accounts:          point.Accounts,
			KnownAccounts:     point.KnownAccounts,
			ComparedAccounts:  point.ComparedAccounts,
			StaleAccounts:     point.StaleAccounts,
			AccountSetHash:    balanceDiagnosticHashDigest(comparisonHashes),
			ObservedSetHash:   balanceDiagnosticHashDigest(observedHashes),
			ErrorCodes:        make([]model.BalanceDiagnosticErrorCode, 0),
			FirstScheduledAt:  since,
			LatestScheduledAt: point.UpdatedAt,
			FirstCollectedAt:  since,
			LatestCollectedAt: until,
			ComparedAt:        point.ComparedAt,
			OldestComparedAt:  point.OldestComparedAt,
			ComparisonStatus:  point.ComparisonStatus,
			ChangeBasis:       point.ChangeBasis,
		}
		observed := balanceDiagnosticObservationBucket(identity, observations, point.Day, point.Currency)
		if diagnosticPoint.Accounts == 0 && observed.Accounts > 0 {
			diagnosticPoint = observed
			diagnosticPoint.DailyDelta = point.DailyDelta
			diagnosticPoint.Balance = point.Balance
			diagnosticPoint.ComparedAccounts = point.ComparedAccounts
			diagnosticPoint.StaleAccounts = point.StaleAccounts
			diagnosticPoint.ComparisonStatus = point.ComparisonStatus
			diagnosticPoint.ChangeBasis = point.ChangeBasis
			diagnosticPoint.ComparedAt = point.ComparedAt
			diagnosticPoint.OldestComparedAt = point.OldestComparedAt
		} else {
			diagnosticPoint.SuccessfulObservations = observed.SuccessfulObservations
			diagnosticPoint.FailedObservations = observed.FailedObservations
			diagnosticPoint.UnknownObservations = observed.UnknownObservations
			diagnosticPoint.AccountSetHash = observed.AccountSetHash
			diagnosticPoint.ObservedSetHash = observed.ObservedSetHash
			diagnosticPoint.ErrorCodes = observed.ErrorCodes
			if observed.FirstCollectedAt > 0 && (diagnosticPoint.FirstCollectedAt == 0 || observed.FirstCollectedAt < diagnosticPoint.FirstCollectedAt) {
				diagnosticPoint.FirstCollectedAt = observed.FirstCollectedAt
			}
			if observed.LatestCollectedAt > diagnosticPoint.LatestCollectedAt {
				diagnosticPoint.LatestCollectedAt = observed.LatestCollectedAt
			}
		}
		result.History = append(result.History, diagnosticPoint)
	}
	if len(result.History) == 0 && status == "ready" {
		result.HistoryStatus = "empty"
	}
	return result, result.HistoryStatus
}

func balanceDiagnosticObservationBucket(identity *balanceDiagnosticIdentity, rows []*model.SiteAccountDailyBalance, day, currency string) model.BalanceDiagnosticPoint {
	point := model.BalanceDiagnosticPoint{
		Day:              day,
		Currency:         currency,
		ComparisonStatus: "unknown",
		ErrorCodes:       make([]model.BalanceDiagnosticErrorCode, 0),
	}
	observed := make([]int64, 0)
	successful := make([]int64, 0)
	observedHashes := make([]string, 0)
	successfulHashes := make([]string, 0)
	errorCounts := make(map[string]int)
	for _, row := range rows {
		if row == nil || row.LocalDay != day || balanceCurrency(row) != currency {
			continue
		}
		observed = append(observed, row.SiteAccountID)
		observedHashes = append(observedHashes, identity.hash(row.SiteAccountID))
		if row.ScheduledAt > 0 && (point.FirstScheduledAt == 0 || row.ScheduledAt < point.FirstScheduledAt) {
			point.FirstScheduledAt = row.ScheduledAt
		}
		if row.ScheduledAt > point.LatestScheduledAt {
			point.LatestScheduledAt = row.ScheduledAt
		}
		if row.CollectedAt > 0 && (point.FirstCollectedAt == 0 || row.CollectedAt < point.FirstCollectedAt) {
			point.FirstCollectedAt = row.CollectedAt
		}
		if row.CollectedAt > point.LatestCollectedAt {
			point.LatestCollectedAt = row.CollectedAt
		}
		switch row.Status {
		case "success":
			if validIntervalBalance(row) {
				successful = append(successful, row.SiteAccountID)
				successfulHashes = append(successfulHashes, identity.hash(row.SiteAccountID))
				point.SuccessfulObservations++
			}
		case "failed":
			point.FailedObservations++
			code := strings.TrimSpace(row.ErrorCode)
			if code == "" || code == provider.CodeUnsupported {
				code = "unsupported"
			}
			errorCounts[code]++
		default:
			point.UnknownObservations++
		}
	}
	point.Accounts = len(observed)
	point.KnownAccounts = len(successful)
	point.AccountSetHash = balanceDiagnosticHashDigest(successfulHashes)
	point.ObservedSetHash = balanceDiagnosticHashDigest(observedHashes)
	codes := make([]string, 0, len(errorCounts))
	for code := range errorCounts {
		codes = append(codes, code)
	}
	sort.Strings(codes)
	for _, code := range codes {
		point.ErrorCodes = append(point.ErrorCodes, model.BalanceDiagnosticErrorCode{Code: code, Count: errorCounts[code]})
	}
	if point.SuccessfulObservations > 0 {
		point.ComparisonStatus = "partial"
	}
	if point.FailedObservations > 0 && point.SuccessfulObservations == 0 {
		point.ComparisonStatus = "incomplete"
	}
	return point
}

func (s *Server) HandleBalanceDiagnostics(c *gin.Context) {
	if isAPITokenWebRequest(c) {
		RespondError(c, http.StatusForbidden, errors.New("balance diagnostics are administrator only"))
		return
	}
	diagnostic, _ := s.buildBalanceDiagnostics(c.Request.Context(), time.Now())
	RespondJSON(c, http.StatusOK, diagnostic)
}
