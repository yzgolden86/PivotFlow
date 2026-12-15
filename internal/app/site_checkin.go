package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/site/credential"
	"github.com/yzgolden86/PivotFlow/internal/site/provider"
)

func (s *siteControlService) outcomeAdmission(ctx context.Context) error {
	probe, cancel := context.WithTimeout(ctx, siteOutcomeWriteTimeout)
	defer cancel()
	return s.outcomes.ready(probe)
}

func outcomeTask(task *model.SiteTask, status, ref, code string) *model.SiteOutcomeTask {
	return &model.SiteOutcomeTask{ID: task.ID, Status: status, ResultRef: ref, Error: code, ProgressJSON: `{"completed":1,"total":1}`}
}

// pendingOutcome never turns a known, uncommitted result into a final failure.
// The same event's transaction may upgrade this unknown row after recovery.
func (s *siteControlService) pendingOutcome(task *model.SiteTask, ref string, err error) {
	code := "site_outcome_pending"
	if errors.Is(err, errSiteOutcomeUnavailable) {
		code = "site_outcome_unavailable"
	}
	ctx, cancel := context.WithTimeout(context.Background(), siteOutcomeWriteTimeout)
	defer cancel()
	s.updateTask(ctx, task, "unknown", ref, code)
}

func (s *siteControlService) recordOutcome(task *model.SiteTask, e model.SiteOutcome) bool {
	if s.outcomes == nil {
		s.pendingOutcome(task, "", errSiteOutcomeUnavailable)
		return false
	}
	if err := s.outcomes.record(e); err != nil {
		ref := ""
		if e.Task != nil {
			ref = e.Task.ResultRef
		}
		s.pendingOutcome(task, ref, err)
		return false
	}
	if e.Task != nil {
		task.Status, task.ResultRef, task.Error = e.Task.Status, e.Task.ResultRef, e.Task.Error
		task.ProgressJSON, task.FinishedAt = e.Task.ProgressJSON, e.OccurredAt
	}
	return true
}

func balanceOutcome(id string, account *model.SiteAccount, site *model.Site, snapshot provider.AccountSnapshot, at int64) model.SiteOutcome {
	currency := strings.ToUpper(strings.TrimSpace(snapshot.Currency))
	if currency == "" {
		currency = strings.ToUpper(strings.TrimSpace(account.BalanceCurrency))
	}
	return model.SiteOutcome{ID: id, Kind: "balance", SiteID: site.ID, SiteAccountID: account.ID,
		LocalDay: time.UnixMilli(at).In(loadSiteLocation(account.Timezone, site.Timezone)).Format("2006-01-02"), OccurredAt: at, Balance: snapshot.Balance, Currency: currency, NativeQuota: snapshot.NativeQuota}
}

func (s *siteControlService) checkin(ctx context.Context, task *model.SiteTask, accountID int64) {
	s.checkinWithTrigger(ctx, task, accountID, "manual", "manual:"+strings.TrimPrefix(task.ID, "st_"))
}

func (s *siteControlService) checkinWithTrigger(ctx context.Context, task *model.SiteTask, accountID int64, trigger, scope string) {
	if err := s.outcomeAdmission(ctx); err != nil {
		s.pendingOutcome(task, "", err)
		return
	}
	account, err := s.store.GetSiteAccount(ctx, accountID)
	if err != nil {
		s.updateTask(ctx, task, "failed", "", "not_found")
		return
	}
	site, err := s.store.GetSite(ctx, account.SiteID)
	if err != nil {
		s.updateTask(ctx, task, "failed", "", "not_found")
		return
	}
	task.SiteID, task.SiteAccountID = site.ID, account.ID
	adapter, err := s.adapter(site)
	if err != nil {
		s.updateTask(ctx, task, "failed", "", provider.ErrorCode(err))
		return
	}
	creds, err := s.operationCredentials(ctx, account, site, adapter)
	if err != nil {
		code := provider.ErrorCode(err)
		if errors.Is(err, credential.ErrCredentialLocked) {
			code = "credential_locked"
		}
		s.updateTask(ctx, task, "failed", "", code)
		return
	}
	location := loadSiteLocation(account.Timezone, site.Timezone)
	day := time.Now().In(location).Format("2006-01-02")
	run, attempt, err := s.store.BeginSiteCheckin(ctx,
		&model.CheckinRun{Trigger: trigger, LocalDay: day, Timezone: location.String(), Status: "running", Total: 1},
		&model.CheckinAttempt{SiteAccountID: account.ID, ProviderID: adapter.ID(), LocalDay: day, TriggerScope: scope, Status: "prepared", StartedAt: time.Now().UnixMilli(), BalanceBefore: account.Balance, BalanceCurrency: account.BalanceCurrency},
		task.ID)
	if err != nil {
		status, code := "failed", provider.CodeRequestFailed
		if errors.Is(err, model.ErrSiteCheckinSettled) {
			status, code = "success", "checkin_already_settled"
		}
		if errors.Is(err, model.ErrSiteCheckinUnresolved) {
			status, code = "unknown", "checkin_outcome_unknown"
		}
		s.updateTask(context.Background(), task, status, "", code)
		return
	}
	ref := fmt.Sprintf("checkin_run:%d", run.ID)
	preCtx, cancelPre := context.WithTimeout(ctx, 20*time.Second)
	pre, preErr := adapter.RefreshAccount(preCtx, provider.RefreshAccountRequest{BaseURL: site.BaseURL, ProxyURL: siteProxyURL(site), Credentials: creds})
	cancelPre()
	if preErr == nil && pre.Balance != nil && finiteBalance(*pre.Balance) {
		at := time.Now().UnixMilli()
		before := balanceOutcome("balance:"+task.ID+":before", account, site, pre, at)
		if !s.recordOutcome(task, before) {
			return
		}
		value := *pre.Balance
		attempt.BalanceBefore = &value
		attempt.BalanceCurrency = before.Currency
	}
	method, known := s.resolveCheckinMethod(ctx, site, adapter)
	result := provider.CheckinResult{}
	sent := false
	switch {
	case ctx.Err() != nil:
		result.Status, err = "cancelled", ctx.Err()
	case known && (method.Status == provider.CheckinMethodDisabled || method.Status == provider.CheckinMethodUnavailable):
		result.Status, result.Message = provider.CheckinUnsupported, "站点已关闭签到或没有签到接口"
		err = &provider.Error{Code: provider.CodeUnsupported}
	default:
		acknowledged, markErr := s.store.MarkSiteCheckinSent(ctx, attempt.ID, attempt.AttemptNo, task.ID, time.Now().UnixMilli())
		if markErr != nil || !acknowledged {
			// No POST is sent on an unconfirmed write, even if it actually committed.
			s.pendingOutcome(task, ref, errSiteOutcomePending)
			return
		}
		sent = true
		result, err = adapter.Checkin(ctx, provider.AccountRequest{BaseURL: site.BaseURL, ProxyURL: siteProxyURL(site), Credentials: creds})
	}
	if provider.ErrorCode(err) == provider.CodeBrowserRequired {
		if statusProvider, ok := adapter.(provider.CheckinStatusProvider); ok {
			statusCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
			checked, statusErr := statusProvider.CheckedInToday(statusCtx, provider.AccountRequest{BaseURL: site.BaseURL, ProxyURL: siteProxyURL(site), Credentials: creds})
			cancel()
			if statusErr == nil && checked {
				result = provider.CheckinResult{Status: provider.CheckinAlreadyChecked, Message: "上游记录今日已签到"}
				err = nil
			}
		}
		if known && method.Status == provider.CheckinMethodTurnstile && err != nil {
			result.Message = turnstileCheckinMessage(adapter)
		}
	}
	if provider.ErrorStatusCode(err) == http.StatusNotFound {
		s.rememberCheckinUnavailable(ctx, site)
	}
	status, code := result.Status, ""
	if err != nil {
		code = safeSiteTaskError(provider.ErrorCode(err))
	}
	if sent && uncertainCheckinResult(result, err) {
		status, code = "unknown", "checkin_outcome_unknown"
		result.Message = "上游签到结果未知，请核对后处理；系统不会自动重复签到"
	}
	if status == "" {
		status, code = "unknown", "checkin_outcome_unknown"
	}
	taskStatus := model.SiteTaskStatusFailed
	switch status {
	case provider.CheckinSuccess:
		taskStatus, code = model.SiteTaskStatusPartial, "checkin_balance_pending"
	case provider.CheckinAlreadyChecked:
		taskStatus = model.SiteTaskStatusSuccess
	case "unknown":
		taskStatus = "unknown"
	case "cancelled":
		taskStatus, code = model.SiteTaskStatusCancelled, "cancelled"
	}
	factCode := code
	if status == provider.CheckinSuccess {
		factCode = ""
	}
	fact := model.SiteOutcome{ID: fmt.Sprintf("checkin:%d:%d:fact", attempt.ID, attempt.AttemptNo), Kind: "checkin", SiteID: site.ID, SiteAccountID: account.ID, LocalDay: day, OccurredAt: time.Now().UnixMilli(),
		Checkin: &model.SiteOutcomeCheckin{AttemptID: attempt.ID, RunID: run.ID, AttemptNo: attempt.AttemptNo, Status: status, ErrorCode: factCode, Message: boundedSiteOutcomeText(result.Message, 2000), RewardText: boundedSiteOutcomeText(result.RewardText, 500), BalanceBefore: attempt.BalanceBefore, BalanceCurrency: attempt.BalanceCurrency}, Task: outcomeTask(task, taskStatus, ref, code)}
	if !s.recordOutcome(task, fact) {
		return
	}
	if status != provider.CheckinSuccess {
		if status == provider.CheckinFailed && ctx.Err() == nil {
			s.notifyCheckinFailure(account, site, day, code)
		}
		return
	}
	// The check-in fact is now durable before even starting the optional GET.
	refreshCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	snapshot, refreshErr := adapter.RefreshAccount(refreshCtx, provider.RefreshAccountRequest{BaseURL: site.BaseURL, ProxyURL: siteProxyURL(site), Credentials: creds})
	cancel()
	if refreshErr != nil || snapshot.Balance == nil || !finiteBalance(*snapshot.Balance) {
		// Keep the fact's partial result explicit. Cancellation does not erase it.
		return
	}
	at := time.Now().UnixMilli()
	if at <= fact.OccurredAt {
		at = fact.OccurredAt + 1
	}
	after := balanceOutcome(fmt.Sprintf("balance:checkin:%d:%d:after", attempt.ID, attempt.AttemptNo), account, site, snapshot, at)
	enrich := &model.SiteOutcomeCheckinBalance{AttemptID: attempt.ID, RunID: run.ID, AttemptNo: attempt.AttemptNo, BalanceAfter: *snapshot.Balance, Currency: after.Currency}
	if attempt.BalanceBefore != nil && strings.EqualFold(strings.TrimSpace(attempt.BalanceCurrency), after.Currency) {
		delta := *snapshot.Balance - *attempt.BalanceBefore
		if finiteBalance(delta) {
			enrich.BalanceDelta = &delta
			if delta > 0.000001 {
				enrich.RewardText = fmt.Sprintf("+%.2f %s", delta, after.Currency)
			}
		}
	}
	after.Refresh = &model.SiteOutcomeRefresh{Status: "success", AccountStatus: "healthy"}
	after.CheckinBalance, after.Task = enrich, outcomeTask(task, model.SiteTaskStatusSuccess, ref, "")
	if !s.recordOutcome(task, after) {
		return
	}
	applyBalanceSnapshot(account, snapshot, at)
	s.evaluateLowBalance(account, site)
}

func uncertainCheckinResult(result provider.CheckinResult, err error) bool {
	if err == nil {
		return false
	}
	if result.OutcomeKnown {
		return false
	}
	switch provider.ErrorCode(err) {
	case provider.CodeBrowserRequired, provider.CodeUnsupported, provider.CodeExpired, provider.CodeUserIDRequired:
		return false
	case provider.CodeRateLimited:
		return provider.ErrorStatusCode(err) != http.StatusTooManyRequests
	}
	return true
}

func boundedSiteOutcomeText(value string, limit int) string {
	// Drop invalid UTF-8 and bound bytes before the journal's immutable encoding.
	value = strings.ToValidUTF8(value, "")
	if len(value) > limit {
		value = value[:limit]
		value = strings.ToValidUTF8(value, "")
	}
	return value
}
