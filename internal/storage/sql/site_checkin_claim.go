package sql

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"

	"github.com/yzgolden86/PivotFlow/internal/model"
)

// ClaimSiteCheckin serializes all triggers for an account/local day. A prepared
// generation is reclaimable, but its old owner then loses the right to send.
func (s *SQLStore) ClaimSiteCheckin(ctx context.Context, input *model.CheckinAttempt, taskID string) (*model.CheckinAttempt, error) {
	var claimed *model.CheckinAttempt
	err := s.WithTransaction(ctx, func(tx *sql.Tx) error {
		var err error
		claimed, err = s.claimSiteCheckinTx(ctx, tx, input, taskID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return claimed, nil
}

// BeginSiteCheckin closes the crash window between creating a run and claiming
// its prepared attempt. Either both rows commit or neither does.
func (s *SQLStore) BeginSiteCheckin(ctx context.Context, run *model.CheckinRun, input *model.CheckinAttempt, taskID string) (*model.CheckinRun, *model.CheckinAttempt, error) {
	if run == nil || input == nil {
		return nil, nil, errors.New("invalid checkin run")
	}
	var claimed *model.CheckinAttempt
	err := s.WithTransaction(ctx, func(tx *sql.Tx) error {
		id, startedAt, err := s.insertCheckinRunTx(ctx, tx, run)
		if err != nil {
			return err
		}
		input.RunID = id
		input.StartedAt = startedAt
		claimed, err = s.claimSiteCheckinTx(ctx, tx, input, taskID)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	return run, claimed, nil
}

func (s *SQLStore) insertCheckinRunTx(ctx context.Context, tx *sql.Tx, run *model.CheckinRun) (int64, int64, error) {
	startedAt := siteNow()
	id, err := s.insertID(ctx, tx, "checkin_runs", "trigger_type,local_day,timezone,status,total,success_count,already_count,browser_required_count,unsupported_count,failed_count,started_at,finished_at,last_error", []any{run.Trigger, run.LocalDay, run.Timezone, run.Status, run.Total, run.SuccessCount, run.AlreadyCount, run.BrowserRequiredCount, run.UnsupportedCount, run.FailedCount, startedAt, 0, run.LastError})
	if err != nil {
		return 0, 0, err
	}
	run.ID = id
	run.StartedAt = startedAt
	return id, startedAt, nil
}

func (s *SQLStore) claimSiteCheckinTx(ctx context.Context, tx *sql.Tx, input *model.CheckinAttempt, taskID string) (*model.CheckinAttempt, error) {
	if input == nil || input.SiteAccountID <= 0 || input.RunID <= 0 || len(input.LocalDay) != 10 || strings.TrimSpace(taskID) == "" || len(taskID) > 64 {
		return nil, errors.New("invalid checkin claim")
	}
	claimed := *input
	claimed.ID = 0
	claimed.TaskID = taskID
	claimed.Status = "prepared"
	claimed.AttemptNo = 1
	if claimed.StartedAt <= 0 {
		claimed.StartedAt = siteNow()
	}
	// SQLite's first write reserves the writer before any stale read.
	if s.IsSQLite() {
		if _, err := s.execTx(ctx, tx, `UPDATE site_accounts SET id=id WHERE id=?`, input.SiteAccountID); err != nil {
			return nil, err
		}
	}
	query := `SELECT id FROM site_accounts WHERE id=? AND deleted_at=0`
	if !s.IsSQLite() {
		query += " FOR UPDATE"
	}
	var accountID int64
	if err := s.queryRowTx(ctx, tx, query, input.SiteAccountID).Scan(&accountID); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, s.q(`SELECT id,run_id,task_id,status,attempt_no,trigger_scope FROM checkin_attempts WHERE site_account_id=? AND local_day=? ORDER BY id DESC`), input.SiteAccountID, input.LocalDay)
	if err != nil {
		return nil, err
	}
	var reuseID, reuseRunID int64
	var reuseTaskID string
	reuseNo := 0
	for rows.Next() {
		var id, runID int64
		var taskID, status, scope string
		var no int
		if err := rows.Scan(&id, &runID, &taskID, &status, &no, &scope); err != nil {
			_ = rows.Close()
			return nil, err
		}
		switch status {
		case "success", "already_checked":
			_ = rows.Close()
			return nil, model.ErrSiteCheckinSettled
		case "in_flight", "running", "unknown":
			_ = rows.Close()
			return nil, model.ErrSiteCheckinUnresolved
		case "prepared":
			if reuseID == 0 {
				reuseID, reuseRunID, reuseTaskID, reuseNo = id, runID, taskID, no
			}
		}
		if input.TriggerScope == "daily" && scope == "daily" {
			reuseID, reuseRunID, reuseTaskID, reuseNo = id, runID, taskID, no
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()
	if reuseID != 0 {
		claimed.ID, claimed.AttemptNo = reuseID, reuseNo+1
		if reuseRunID != claimed.RunID {
			if _, err := s.execTx(ctx, tx, `UPDATE checkin_runs SET status='cancelled',finished_at=?,last_error='checkin_claim_superseded' WHERE id=? AND status='running'`, claimed.StartedAt, reuseRunID); err != nil {
				return nil, err
			}
		}
		if reuseTaskID != "" && reuseTaskID != taskID {
			if _, err := s.execTx(ctx, tx, `UPDATE site_tasks SET status='cancelled',error='checkin_claim_superseded',finished_at=? WHERE id=? AND status IN ('queued','running')`, claimed.StartedAt, reuseTaskID); err != nil {
				return nil, err
			}
		}
		_, err := s.execTx(ctx, tx, `UPDATE checkin_attempts SET run_id=?,task_id=?,status='prepared',reward_text='',balance_before=?,balance_after=NULL,balance_delta=NULL,balance_currency=?,message='',error_code='',retry_after_at=0,started_at=?,finished_at=0,attempt_no=? WHERE id=?`, claimed.RunID, taskID, claimed.BalanceBefore, claimed.BalanceCurrency, claimed.StartedAt, claimed.AttemptNo, reuseID)
		if err != nil {
			return nil, err
		}
		return &claimed, nil
	}
	claimed.ID, err = s.insertID(ctx, tx, "checkin_attempts", "run_id,task_id,site_account_id,provider_id,local_day,trigger_scope,status,reward_text,balance_before,balance_after,balance_delta,balance_currency,message,error_code,retry_after_at,started_at,finished_at,attempt_no", []any{claimed.RunID, taskID, claimed.SiteAccountID, claimed.ProviderID, claimed.LocalDay, claimed.TriggerScope, "prepared", "", claimed.BalanceBefore, nil, nil, claimed.BalanceCurrency, "", "", 0, claimed.StartedAt, 0, claimed.AttemptNo})
	if err != nil {
		return nil, err
	}
	return &claimed, nil
}

// MarkSiteCheckinSent must be acknowledged before the only non-idempotent POST.
func (s *SQLStore) MarkSiteCheckinSent(ctx context.Context, id int64, no int, taskID string, now int64) (bool, error) {
	result, err := s.ExecContext(ctx, `UPDATE checkin_attempts SET status='in_flight',started_at=? WHERE id=? AND attempt_no=? AND task_id=? AND status='prepared'`, now, id, no, taskID)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

// RecoverSiteCheckins runs only after all durable known outcomes are replayed.
// Legacy running rows had no acknowledged send boundary and remain ambiguous.
func (s *SQLStore) RecoverSiteCheckins(ctx context.Context, now int64) error {
	return s.WithTransaction(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT id,run_id,task_id,site_account_id FROM checkin_attempts WHERE status IN ('running','in_flight')`)
		if err != nil {
			return err
		}
		type interrupted struct {
			id, run, account int64
			task             string
		}
		pending := []interrupted{}
		for rows.Next() {
			var a interrupted
			if err := rows.Scan(&a.id, &a.run, &a.task, &a.account); err != nil {
				_ = rows.Close()
				return err
			}
			pending = append(pending, a)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return err
		}
		_ = rows.Close()
		for _, a := range pending {
			if _, err := s.execTx(ctx, tx, `UPDATE checkin_attempts SET status='unknown',error_code='checkin_outcome_unknown',message='上游结果未知，请核对上游签到状态后处理',finished_at=? WHERE id=? AND status IN ('running','in_flight')`, now, a.id); err != nil {
				return err
			}
			if _, err := s.execTx(ctx, tx, `UPDATE checkin_runs SET status='unknown',last_error='checkin_outcome_unknown',finished_at=? WHERE id=? AND status='running'`, now, a.run); err != nil {
				return err
			}
			if a.task != "" {
				if _, err := s.execTx(ctx, tx, `UPDATE site_tasks SET status='unknown',error='checkin_outcome_unknown',result_ref=?,finished_at=? WHERE id=? AND status IN ('queued','running')`, "checkin_run:"+strconv.FormatInt(a.run, 10), now, a.task); err != nil {
					return err
				}
			}
			if _, err := s.execTx(ctx, tx, `UPDATE site_accounts SET last_checkin_status='unknown' WHERE id=?`, a.account); err != nil {
				return err
			}
		}
		return nil
	})
}
