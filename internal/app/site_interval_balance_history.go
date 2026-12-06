package app

import (
	"slices"
	"strings"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/site/provider"
)

type intervalAccountHistory struct {
	latest          *model.SiteAccountDailyBalance
	successful      []*model.SiteAccountDailyBalance
	currencyChanged bool
}

func validIntervalBalance(sample *model.SiteAccountDailyBalance) bool {
	return sample != nil && sample.Status == "success" && sample.Balance != nil && finiteBalance(*sample.Balance) && strings.TrimSpace(sample.Currency) != ""
}

func balanceCurrency(sample *model.SiteAccountDailyBalance) string {
	if sample == nil {
		return ""
	}
	return strings.ToUpper(strings.TrimSpace(sample.Currency))
}

func intervalAccountDays(samples []*model.SiteAccountDailyBalance) map[string]map[int64]*intervalAccountHistory {
	days := make(map[string]map[int64]*intervalAccountHistory)
	supported := make(map[int64]bool)
	for _, sample := range samples {
		if validIntervalBalance(sample) {
			supported[sample.SiteAccountID] = true
		}
	}
	for _, sample := range samples {
		if sample == nil || sample.SiteAccountID <= 0 || sample.ScheduledAt <= 0 || sample.Status == "failed" && sample.ErrorCode == provider.CodeUnsupported && !supported[sample.SiteAccountID] {
			continue
		}
		day, err := time.Parse("2006-01-02", sample.LocalDay)
		if err != nil || day.Format("2006-01-02") != sample.LocalDay {
			continue
		}
		accounts := days[sample.LocalDay]
		if accounts == nil {
			accounts = make(map[int64]*intervalAccountHistory)
			days[sample.LocalDay] = accounts
		}
		account := accounts[sample.SiteAccountID]
		if account == nil {
			account = &intervalAccountHistory{}
			accounts[sample.SiteAccountID] = account
		}
		if account.latest == nil || sample.ScheduledAt > account.latest.ScheduledAt || sample.ScheduledAt == account.latest.ScheduledAt && sample.CollectedAt > account.latest.CollectedAt {
			account.latest = sample
		}
		if validIntervalBalance(sample) {
			account.successful = append(account.successful, sample)
		}
	}
	for _, accounts := range days {
		for _, account := range accounts {
			slices.SortFunc(account.successful, func(a, b *model.SiteAccountDailyBalance) int {
				if a.ScheduledAt < b.ScheduledAt {
					return -1
				}
				if a.ScheduledAt > b.ScheduledAt {
					return 1
				}
				if a.CollectedAt < b.CollectedAt {
					return -1
				}
				if a.CollectedAt > b.CollectedAt {
					return 1
				}
				return 0
			})
			for _, sample := range account.successful {
				if balanceCurrency(sample) != balanceCurrency(account.successful[0]) {
					account.currencyChanged = true
				}
			}
		}
	}
	return days
}

func (h *intervalAccountHistory) lastSuccess() *model.SiteAccountDailyBalance {
	if h == nil || len(h.successful) == 0 {
		return nil
	}
	return h.successful[len(h.successful)-1]
}

// Prefer a shared successful slot for intraday baselines. A newly added
// account with only one observation cannot erase comparisons already measured
// for other accounts, and is excluded from the delta until it has a baseline.
func commonIntervalBaseline(accounts map[int64]*intervalAccountHistory, previous map[int64]*intervalAccountHistory, currency string) int64 {
	var candidates map[int64]int
	count := 0
	for id, account := range accounts {
		before := previous[id]
		if account.currencyChanged || len(account.successful) < 2 || before.lastSuccess() != nil {
			continue
		}
		if balanceCurrency(account.lastSuccess()) != currency {
			continue
		}
		count++
		if candidates == nil {
			candidates = make(map[int64]int)
		}
		seen := make(map[int64]bool)
		for _, sample := range account.successful {
			if sample.ScheduledAt >= account.lastSuccess().ScheduledAt {
				continue
			}
			if !seen[sample.ScheduledAt] {
				candidates[sample.ScheduledAt]++
				seen[sample.ScheduledAt] = true
			}
		}
	}
	first := int64(0)
	for slot, matches := range candidates {
		if matches == count && (first == 0 || slot < first) {
			first = slot
		}
	}
	return first
}

func intervalCurrencyPoint(day, currency string, accounts, previous map[int64]*intervalAccountHistory) model.SiteBalanceHistoryPoint {
	point := model.SiteBalanceHistoryPoint{Day: day, Currency: currency, ComparisonStatus: "baseline"}
	ids := make([]int64, 0, len(accounts))
	for id := range accounts {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	point.Accounts = len(ids)
	full := len(previous) == len(accounts) && len(previous) > 0
	common := commonIntervalBaseline(accounts, previous, currency)
	balances, changes := make([]float64, 0, len(ids)), make([]float64, 0, len(ids))
	basis := ""
	firstSlot := int64(0)
	for _, id := range ids {
		account := accounts[id]
		point.ScheduledAt = max(point.ScheduledAt, account.latest.ScheduledAt)
		point.UpdatedAt = max(point.UpdatedAt, account.latest.CollectedAt)
		if validIntervalBalance(account.latest) && balanceCurrency(account.latest) == currency {
			point.KnownAccounts++
			balances = append(balances, *account.latest.Balance)
		}
		last := account.lastSuccess()
		prior := previous[id]
		if account.currencyChanged || last == nil || balanceCurrency(last) != currency || prior != nil && (prior.currencyChanged || prior.lastSuccess() != nil && balanceCurrency(prior.lastSuccess()) != currency) {
			full = false
			continue
		}
		before, accountBasis := prior.lastSuccess(), "previous_day"
		if before == nil {
			full = false
			accountBasis = "first_sample"
			before = account.successful[0]
			if common > 0 {
				for _, sample := range account.successful {
					if sample.ScheduledAt == common {
						before = sample
						break
					}
				}
			}
		}
		if last.ScheduledAt <= before.ScheduledAt {
			full = false
			continue
		}
		if !validIntervalBalance(account.latest) || prior != nil && !validIntervalBalance(prior.latest) {
			point.StaleAccounts++
			full = false
		}
		if basis == "" {
			basis = accountBasis
		} else if basis != accountBasis {
			basis = "account_samples"
		}
		if accountBasis == "first_sample" {
			if firstSlot == 0 {
				firstSlot = before.ScheduledAt
			} else if firstSlot != before.ScheduledAt {
				basis = "account_samples"
			}
		}
		changes = append(changes, *last.Balance-*before.Balance)
		point.ComparedAccounts++
		point.ComparedAt = max(point.ComparedAt, last.CollectedAt)
		if point.OldestComparedAt == 0 || last.CollectedAt < point.OldestComparedAt {
			point.OldestComparedAt = last.CollectedAt
		}
	}
	// Include disappeared members of the prior cohort in coverage, without
	// inventing a current balance or a delta for them.
	for id := range previous {
		if accounts[id] == nil {
			point.Accounts++
			full = false
		}
	}
	if point.KnownAccounts == point.Accounts {
		point.Balance = finiteBalanceSum(balances)
	}
	if len(changes) > 0 {
		point.DailyDelta = finiteBalanceSum(changes)
		point.ChangeBasis = basis
		point.ComparisonStatus = "partial"
		if full && point.ComparedAccounts == point.Accounts {
			point.ComparisonStatus = "complete"
		}
		if point.DailyDelta == nil {
			point.ComparisonStatus, point.DailyDelta = "overflow", nil
		}
	} else if point.KnownAccounts != point.Accounts {
		point.ComparisonStatus = "incomplete"
	} else {
		for _, account := range accounts {
			if account.currencyChanged {
				point.ComparisonStatus = "coverage_changed"
			}
		}
	}
	return point
}

func mergeIntervalBalanceHistory(legacy, samples []*model.SiteAccountDailyBalance, visibleStart string) []model.SiteBalanceHistoryPoint {
	days := intervalAccountDays(samples)
	points := make([]model.SiteBalanceHistoryPoint, 0)
	for day, accounts := range days {
		if day < visibleStart {
			continue
		}
		date, _ := time.Parse("2006-01-02", day)
		previousDay := days[date.AddDate(0, 0, -1).Format("2006-01-02")]
		groups := make(map[string]map[int64]*intervalAccountHistory)
		for id, account := range accounts {
			currency := balanceCurrency(account.latest)
			if currency == "" {
				currency = balanceCurrency(account.lastSuccess())
			}
			if currency == "" {
				currency = balanceCurrency(previousDay[id].lastSuccess())
			}
			if groups[currency] == nil {
				groups[currency] = make(map[int64]*intervalAccountHistory)
			}
			groups[currency][id] = account
		}
		for currency, group := range groups {
			previous := make(map[int64]*intervalAccountHistory)
			for id, account := range previousDay {
				priorCurrency := balanceCurrency(account.latest)
				if priorCurrency == "" {
					priorCurrency = balanceCurrency(account.lastSuccess())
				}
				if priorCurrency == currency {
					previous[id] = account
				}
			}
			points = append(points, intervalCurrencyPoint(day, currency, group, previous))
		}
	}
	// Original fixed daily observations retain their historical interpretation.
	for _, point := range aggregateDailyBalanceHistory(legacy, visibleStart) {
		if days[point.Day] == nil {
			points = append(points, point)
		}
	}
	slices.SortFunc(points, func(a, b model.SiteBalanceHistoryPoint) int {
		if a.Day != b.Day {
			return strings.Compare(a.Day, b.Day)
		}
		return strings.Compare(a.Currency, b.Currency)
	})
	return points
}
