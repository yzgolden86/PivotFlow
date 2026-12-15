package model

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"
)

var ErrSiteOutcomeConflict = errors.New("site outcome identity conflict")
var ErrSiteCheckinDecisionConflict = errors.New("site_checkin_decision_conflict")

// SiteOutcome carries only observations and their local result, never credentials
// or provider response bodies. The journal and primary store share its encoding.
type SiteOutcome struct {
	Decision       *SiteOutcomeDecision       `json:"decision,omitempty"`
	Sample         *SiteOutcomeSample         `json:"sample,omitempty"`
	Refresh        *SiteOutcomeRefresh        `json:"refresh,omitempty"`
	CheckinBalance *SiteOutcomeCheckinBalance `json:"checkin_balance,omitempty"`
	ID             string                     `json:"id"`
	Kind           string                     `json:"kind"`
	SiteID         int64                      `json:"site_id"`
	SiteAccountID  int64                      `json:"site_account_id"`
	OccurredAt     int64                      `json:"occurred_at"`
	LocalDay       string                     `json:"local_day"`
	Balance        *float64                   `json:"balance,omitempty"`
	Currency       string                     `json:"currency,omitempty"`
	Task           *SiteOutcomeTask           `json:"task,omitempty"`
	Checkin        *SiteOutcomeCheckin        `json:"checkin,omitempty"`
	NativeQuota    *SiteNativeQuota           `json:"native_quota,omitempty"`
}

type SiteOutcomeTask struct {
	ID           string `json:"id"`
	Status       string `json:"status"`
	Error        string `json:"error,omitempty"`
	ResultRef    string `json:"result_ref"`
	ProgressJSON string `json:"progress_json"`
}

func (e SiteOutcome) Validate() error {
	if e.ID == "" || strings.TrimSpace(e.ID) != e.ID || len(e.ID) > 191 || e.SiteID <= 0 || e.SiteAccountID <= 0 || e.OccurredAt <= 0 {
		return errors.New("invalid site outcome identity")
	}
	day, err := time.Parse("2006-01-02", e.LocalDay)
	if err != nil || day.Format("2006-01-02") != e.LocalDay {
		return errors.New("invalid site outcome local day")
	}
	switch e.Kind {
	case "sample":
		sample := e.Sample
		if sample == nil || sample.ScheduledAt <= 0 || e.OccurredAt < sample.ScheduledAt || e.Checkin != nil || e.Refresh != nil {
			return errors.New("invalid scheduled outcome")
		}
		switch sample.Status {
		case "success":
			if e.Balance == nil || !finiteOutcomeAmount(e.Balance) || e.Currency == "" || len(e.Currency) > 16 {
				return errors.New("invalid scheduled balance")
			}
		case "failed":
			if e.Balance != nil || len(sample.ErrorCode) > 64 {
				return errors.New("failed observation must have no balance")
			}
		default:
			return errors.New("invalid sample status")
		}
	case "refresh":
		if e.Refresh == nil || e.Checkin != nil {
			return errors.New("invalid refresh result")
		}
		if e.Balance != nil && (!finiteOutcomeAmount(e.Balance) || e.Currency == "" || len(e.Currency) > 16) {
			return errors.New("invalid refresh balance")
		}
	case "balance":
		if e.Checkin != nil || e.Balance == nil || !finiteOutcomeAmount(e.Balance) || e.Currency == "" || len(e.Currency) > 16 || e.Currency != strings.TrimSpace(e.Currency) {
			return errors.New("invalid site outcome balance")
		}
	case "checkin":
		c := e.Checkin
		if c == nil || c.AttemptID <= 0 || c.RunID <= 0 || c.AttemptNo <= 0 || len(c.ErrorCode) > 64 || len(c.RewardText) > 500 || len(c.Message) > 2000 || len(c.BalanceCurrency) > 16 || !finiteOutcomeAmount(c.BalanceBefore) || !finiteOutcomeAmount(c.BalanceAfter) || !finiteOutcomeAmount(c.BalanceDelta) || e.Balance != nil || e.Currency != "" {
			return errors.New("invalid site outcome checkin")
		}
		switch c.Status {
		case "success", "already_checked", "browser_required", "unsupported", "failed", "cancelled", "unknown":
		default:
			return errors.New("invalid checkin outcome status")
		}
	default:
		return errors.New("invalid site outcome kind")
	}
	if d := e.Decision; d != nil {
		if e.Kind != "checkin" || e.Checkin.Status != "already_checked" || (d.Source != "operator" && d.Source != "upstream_status") {
			return errors.New("invalid checkin reconciliation")
		}
	}
	if e.Sample != nil && e.Kind != "sample" {
		return errors.New("sample kind mismatch")
	}
	if r := e.Refresh; r != nil {
		if (e.Kind != "balance" && e.Kind != "refresh") || (r.Status != "success" && r.Status != "failed") || len(r.Error) > 64 {
			return errors.New("invalid refresh outcome")
		}
		switch r.AccountStatus {
		case "healthy", "error", "expired":
		default:
			return errors.New("invalid refresh account state")
		}
	}
	if b := e.CheckinBalance; b != nil {
		if e.Kind != "balance" || b.AttemptID <= 0 || b.RunID <= 0 || b.AttemptNo <= 0 || b.Currency != e.Currency || b.BalanceAfter != *e.Balance || !finiteOutcomeAmount(&b.BalanceAfter) || !finiteOutcomeAmount(b.BalanceDelta) || len(b.RewardText) > 500 {
			return errors.New("invalid checkin balance enrichment")
		}
	}
	if e.Task != nil {
		t := e.Task
		if t.ID == "" || len(t.ID) > 64 || len(t.Error) > 64 || len(t.ResultRef) > 191 || len(t.ProgressJSON) > 65536 || !json.Valid([]byte(t.ProgressJSON)) {
			return errors.New("invalid site outcome task")
		}
		switch t.Status {
		case SiteTaskStatusSuccess, SiteTaskStatusPartial, SiteTaskStatusFailed, SiteTaskStatusCancelled, "unknown":
		default:
			return errors.New("invalid site outcome task status")
		}
	}
	if quota := e.NativeQuota; quota != nil {
		if err := quota.Validate(); err != nil {
			return err
		}
		if (e.Kind != "balance" && e.Kind != "refresh" && e.Kind != "sample") || (e.Refresh != nil && e.Refresh.Status != "success") || (e.Sample != nil && e.Sample.Status != "success") {
			return errors.New("native quota requires a successful observation")
		}
	}
	return nil
}

// Payload returns the immutable bytes and hash used for journal/receipt equality.
func (e SiteOutcome) Payload() ([]byte, string, error) {
	if err := e.Validate(); err != nil {
		return nil, "", err
	}
	payload, err := json.Marshal(e)
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(payload)
	return payload, hex.EncodeToString(sum[:]), nil
}

// SiteOutcomeReceipt is read from the primary, never from an asynchronous replica.
type SiteOutcomeReceipt struct {
	ID        string `json:"id"`
	Hash      string `json:"hash"`
	AppliedAt int64  `json:"applied_at"`
}

// SiteOutcomeCheckin identifies exactly one sent attempt generation.
type SiteOutcomeCheckin struct {
	AttemptID       int64    `json:"attempt_id"`
	RunID           int64    `json:"run_id"`
	AttemptNo       int      `json:"attempt_no"`
	Status          string   `json:"status"`
	ErrorCode       string   `json:"error_code,omitempty"`
	Message         string   `json:"message,omitempty"`
	RewardText      string   `json:"reward_text,omitempty"`
	BalanceBefore   *float64 `json:"balance_before,omitempty"`
	BalanceAfter    *float64 `json:"balance_after,omitempty"`
	BalanceDelta    *float64 `json:"balance_delta,omitempty"`
	BalanceCurrency string   `json:"balance_currency,omitempty"`
	RetryAfterAt    int64    `json:"retry_after_at,omitempty"`
}

func finiteOutcomeAmount(value *float64) bool {
	return value == nil || (!math.IsNaN(*value) && !math.IsInf(*value, 0))
}

var ErrSiteCheckinUnresolved = errors.New("checkin_outcome_unknown")
var ErrSiteCheckinSettled = errors.New("checkin_already_settled")

// SiteOutcomeCheckinBalance enriches an already saved fact; it cannot change
// the check-in's status or sent generation.
type SiteOutcomeCheckinBalance struct {
	AttemptID    int64    `json:"attempt_id"`
	RunID        int64    `json:"run_id"`
	AttemptNo    int      `json:"attempt_no"`
	BalanceAfter float64  `json:"balance_after"`
	BalanceDelta *float64 `json:"balance_delta,omitempty"`
	Currency     string   `json:"currency"`
	RewardText   string   `json:"reward_text,omitempty"`
}

type SiteOutcomeRefresh struct {
	Status        string `json:"status"`
	AccountStatus string `json:"account_status"`
	Error         string `json:"error,omitempty"`
}

// SiteOutcomeSample completes an already claimed slot without another GET.
type SiteOutcomeSample struct {
	ScheduledAt int64  `json:"scheduled_at"`
	Interval    bool   `json:"interval"`
	Status      string `json:"status"`
	ErrorCode   string `json:"error_code,omitempty"`
}

// A reconciliation is a distinct known fact, with its source retained for audit.
type SiteOutcomeDecision struct {
	Source string `json:"source"`
}

// SiteCheckinRecoveryClaim is the durable owner of one manual reconciliation.
// Its source and time make the resulting journal event stable across retries
// and processes.
type SiteCheckinRecoveryClaim struct {
	AttemptID     int64  `json:"attempt_id"`
	SiteAccountID int64  `json:"site_account_id"`
	RunID         int64  `json:"run_id"`
	AttemptNo     int    `json:"attempt_no"`
	LocalDay      string `json:"local_day"`
	Source        string `json:"source"`
	DecidedAt     int64  `json:"decided_at"`
}

// SiteCheckinRecoveryReplay is a durable decision whose journal event was
// never observed. The snapshot identifies the exact sent generation so replay
// can rebuild the same immutable event without contacting the provider.
type SiteCheckinRecoveryReplay struct {
	SiteCheckinRecoveryClaim
	TaskID          string   `json:"task_id"`
	SiteID          int64    `json:"site_id"`
	RewardText      string   `json:"reward_text"`
	BalanceBefore   *float64 `json:"balance_before,omitempty"`
	BalanceCurrency string   `json:"balance_currency"`
	RunStatus       string   `json:"run_status"`
	TaskStatus      string   `json:"task_status"`
}
