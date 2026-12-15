package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/site/provider"
)

// Recovery has no branch that sends Checkin. A negative status read leaves the
// original attempt unresolved: it is not authorization to replay a POST.
func (s *siteControlService) handleCheckinRecovery(c *gin.Context) {
	accountID, err := ParseInt64Param(c, "id")
	var input struct {
		AttemptID int64  `json:"attempt_id"`
		AttemptNo int    `json:"attempt_no"`
		Action    string `json:"action"`
		Confirmed bool   `json:"confirmed"`
	}
	if err != nil || c.ShouldBindJSON(&input) != nil || input.AttemptID <= 0 || input.AttemptNo <= 0 || (input.Action != "recheck" && input.Action != "confirm_checked") || (input.Action == "confirm_checked" && !input.Confirmed) {
		RespondErrorMsg(c, 400, "invalid_request")
		return
	}
	ctx := c.Request.Context()
	attempt, err := s.store.GetCheckinAttempt(ctx, input.AttemptID)
	if err != nil || attempt.SiteAccountID != accountID {
		RespondErrorMsg(c, 404, "not_found")
		return
	}
	if attempt.AttemptNo != input.AttemptNo {
		RespondErrorMsg(c, 409, "conflict")
		return
	}
	if attempt.Status == provider.CheckinAlreadyChecked {
		RespondJSON(c, 200, gin.H{"status": "already_checked", "task_id": attempt.TaskID})
		return
	}
	if attempt.Status != "unknown" || s.registeredSiteTask(attempt.TaskID) != nil {
		RespondErrorMsg(c, 409, "checkin_outcome_unknown")
		return
	}
	if err := s.outcomeAdmission(ctx); err != nil {
		RespondErrorMsg(c, 503, "site_outcome_pending")
		return
	}
	account, err := s.store.GetSiteAccount(ctx, accountID)
	if err != nil {
		RespondErrorMsg(c, 404, "not_found")
		return
	}
	site, err := s.store.GetSite(ctx, account.SiteID)
	if err != nil {
		RespondErrorMsg(c, 404, "not_found")
		return
	}
	source := "operator"
	if input.Action == "recheck" {
		if time.Now().In(loadSiteLocation(account.Timezone, site.Timezone)).Format("2006-01-02") != attempt.LocalDay {
			RespondErrorMsg(c, 409, "checkin_status_wrong_day")
			return
		}
		adapter, adapterErr := s.adapter(site)
		if adapterErr != nil {
			RespondErrorMsg(c, 409, "unsupported")
			return
		}
		reader, ok := adapter.(provider.CheckinStatusProvider)
		if !ok {
			RespondErrorMsg(c, 409, "unsupported")
			return
		}
		creds, credErr := s.operationCredentials(ctx, account, site, adapter)
		if credErr != nil {
			RespondErrorMsg(c, 503, safeSiteTaskError(provider.ErrorCode(credErr)))
			return
		}
		readCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		checked, readErr := reader.CheckedInToday(readCtx, provider.AccountRequest{BaseURL: site.BaseURL, ProxyURL: siteProxyURL(site), Credentials: creds})
		if readCtx.Err() != nil {
			readErr = readCtx.Err()
		}
		cancel()
		if readErr != nil {
			RespondErrorMsg(c, 503, safeSiteTaskError(provider.ErrorCode(readErr)))
			return
		}
		if !checked {
			RespondJSON(c, 200, gin.H{"status": "unknown", "task_id": attempt.TaskID, "message": "上游尚未确认已签到，原记录保持未知；不会重复发送签到"})
			return
		}
		source = "upstream_status"
	}
	claim, claimErr := s.store.ClaimSiteCheckinRecovery(ctx, attempt.ID, attempt.AttemptNo, account.ID, attempt.LocalDay, source, time.Now().UnixMilli())
	if errors.Is(claimErr, model.ErrSiteCheckinDecisionConflict) || errors.Is(claimErr, model.ErrSiteCheckinSettled) {
		RespondErrorMsg(c, 409, "checkin_recovery_conflict")
		return
	}
	if claimErr != nil {
		RespondErrorMsg(c, 503, "site_outcome_pending")
		return
	}
	message := "已由用户人工确认该记录已签到"
	if input.Action == "recheck" {
		message = "已核对上游签到状态"
	}
	event := model.SiteOutcome{ID: fmt.Sprintf("decision:%d:%d:%s", claim.AttemptID, claim.AttemptNo, claim.Source), Kind: "checkin", SiteID: site.ID, SiteAccountID: claim.SiteAccountID, OccurredAt: claim.DecidedAt, LocalDay: claim.LocalDay, Decision: &model.SiteOutcomeDecision{Source: claim.Source},
		Checkin: &model.SiteOutcomeCheckin{AttemptID: attempt.ID, RunID: attempt.RunID, AttemptNo: attempt.AttemptNo, Status: provider.CheckinAlreadyChecked, Message: message, RewardText: attempt.RewardText, BalanceBefore: attempt.BalanceBefore, BalanceCurrency: attempt.BalanceCurrency}}
	if attempt.TaskID != "" {
		task, taskErr := s.store.GetSiteTask(ctx, attempt.TaskID)
		if taskErr != nil {
			RespondErrorMsg(c, 503, "site_outcome_pending")
			return
		}
		event.Task = outcomeTask(task, model.SiteTaskStatusSuccess, fmt.Sprintf("checkin_run:%d", attempt.RunID), "")
	}
	if err := s.outcomes.record(event); err != nil {
		RespondErrorMsg(c, 503, "site_outcome_pending")
		return
	}
	RespondJSON(c, 200, gin.H{"status": "already_checked", "task_id": attempt.TaskID, "source": claim.Source})
}
