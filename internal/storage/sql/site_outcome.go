package sql

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
)

func (s *SQLStore) GetSiteOutcomeReceipt(ctx context.Context, id string) (*model.SiteOutcomeReceipt, error) {
	r := &model.SiteOutcomeReceipt{ID: id}
	err := s.QueryRowContext(ctx, `SELECT event_hash,applied_at FROM site_outcome_receipts WHERE id=?`, id).Scan(&r.Hash, &r.AppliedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return r, nil
}

// ApplySiteOutcome never reaches the provider. Retrying after a lost commit
// acknowledgement only inspects the same receipt and repeats local SQL.
func (s *SQLStore) ApplySiteOutcome(ctx context.Context, e model.SiteOutcome) error {
	_, hash, err := e.Payload()
	if err != nil {
		return err
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	claim := hex.EncodeToString(nonce[:])
	return s.WithTransaction(ctx, func(tx *sql.Tx) error {
		insert := `INSERT INTO site_outcome_receipts(id,event_hash,claim_token,site_account_id,occurred_at,applied_at) VALUES(?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING`
		if s.IsMySQL() {
			insert = `INSERT INTO site_outcome_receipts(id,event_hash,claim_token,site_account_id,occurred_at,applied_at) VALUES(?,?,?,?,?,?) ON DUPLICATE KEY UPDATE id=id`
		}
		if _, err := s.execTx(ctx, tx, insert, e.ID, hash, claim, e.SiteAccountID, e.OccurredAt, siteNow()); err != nil {
			return err
		}
		// RowsAffected is ambiguous with MySQL CLIENT_FOUND_ROWS. A per-apply
		// claim proves whether this transaction owns the new receipt instead.
		var stored, owner string
		receiptQuery := `SELECT event_hash,claim_token FROM site_outcome_receipts WHERE id=?`
		if !s.IsSQLite() {
			receiptQuery += " FOR UPDATE"
		}
		if err := s.queryRowTx(ctx, tx, receiptQuery, e.ID).Scan(&stored, &owner); err != nil {
			return err
		}
		if stored != hash {
			return model.ErrSiteOutcomeConflict
		}
		if owner != claim {
			return nil
		}
		var accountDeletedAt, siteDeletedAt int64
		query := `SELECT a.deleted_at,s.deleted_at FROM site_accounts a JOIN sites s ON s.id=a.site_id WHERE a.id=? AND a.site_id=?`
		if !s.IsSQLite() {
			query += " FOR UPDATE"
		}
		targetErr := s.queryRowTx(ctx, tx, query, e.SiteAccountID, e.SiteID).Scan(&accountDeletedAt, &siteDeletedAt)
		if errors.Is(targetErr, sql.ErrNoRows) {
			var deletedAt int64
			query := `SELECT deleted_at FROM site_outcome_target_tombstones WHERE account_id=? AND site_id=?`
			if !s.IsSQLite() {
				query += " FOR UPDATE"
			}
			if err := s.queryRowTx(ctx, tx, query, e.SiteAccountID, e.SiteID).Scan(&deletedAt); err != nil {
				return fmt.Errorf("site outcome target deletion witness: %w", err)
			}
			if deletedAt <= 0 {
				return errors.New("site outcome target deletion witness is invalid")
			}
			return nil
		}
		if targetErr != nil {
			return fmt.Errorf("site outcome target: %w", targetErr)
		}
		if accountDeletedAt != 0 || siteDeletedAt != 0 {
			return nil
		}
		if e.Kind == "balance" || e.Kind == "refresh" || e.Kind == "sample" {
			if err := s.applySiteNativeQuota(ctx, tx, e); err != nil {
				return err
			}
		}
		if e.Kind == "checkin" {
			if err := s.applyCheckinFact(ctx, tx, e); err != nil {
				return err
			}
		} else if e.Balance != nil {
			if _, err := s.execTx(ctx, tx, `UPDATE site_accounts SET balance=?,balance_currency=?,balance_updated_at=? WHERE id=? AND balance_updated_at<?`, e.Balance, e.Currency, e.OccurredAt, e.SiteAccountID, e.OccurredAt); err != nil {
				return err
			}
			if e.Kind != "sample" {
				snapshot := `INSERT INTO site_account_balance_snapshots(site_account_id,local_day,currency,balance,updated_at,created_at) VALUES(?,?,?,?,?,?) ON CONFLICT(site_account_id,local_day,currency) DO UPDATE SET balance=excluded.balance,updated_at=excluded.updated_at WHERE site_account_balance_snapshots.updated_at<excluded.updated_at`
				if s.IsMySQL() {
					snapshot = `INSERT INTO site_account_balance_snapshots(site_account_id,local_day,currency,balance,updated_at,created_at) VALUES(?,?,?,?,?,?) ON DUPLICATE KEY UPDATE balance=IF(updated_at<VALUES(updated_at),VALUES(balance),balance),updated_at=GREATEST(updated_at,VALUES(updated_at))`
				}
				if _, err := s.execTx(ctx, tx, snapshot, e.SiteAccountID, e.LocalDay, e.Currency, e.Balance, e.OccurredAt, siteNow()); err != nil {
					return err
				}
			}
		}
		if sample := e.Sample; sample != nil {
			view := s.newTransactionView(tx)
			completion := &model.SiteAccountDailyBalance{SiteAccountID: e.SiteAccountID, LocalDay: e.LocalDay, Currency: e.Currency, Balance: e.Balance, Status: sample.Status, ErrorCode: sample.ErrorCode, ScheduledAt: sample.ScheduledAt, CollectedAt: e.OccurredAt}
			var completed bool
			var err error
			if sample.Interval {
				completed, err = view.CompleteSiteAccountBalanceSample(ctx, completion)
			} else {
				completed, err = view.CompleteSiteAccountDailyBalance(ctx, completion)
			}
			if err != nil {
				return err
			}
			if !completed {
				return errors.New("scheduled slot missing or already has another outcome")
			}
		}
		if r := e.Refresh; r != nil {
			if _, err := s.execTx(ctx, tx, `UPDATE site_accounts SET last_refresh_at=?,last_refresh_status=?,status=CASE WHEN status='disabled' THEN status ELSE ? END,last_error=?,consecutive_failures=CASE WHEN ?='success' THEN 0 ELSE consecutive_failures+1 END WHERE id=? AND last_refresh_at<?`, e.OccurredAt, r.Status, r.AccountStatus, r.Error, r.Status, e.SiteAccountID, e.OccurredAt); err != nil {
				return err
			}
			if r.AccountStatus == "expired" {
				if _, err := s.execTx(ctx, tx, `UPDATE channels SET enabled=0,updated_at=?,config_revision=config_revision+1 WHERE enabled=1 AND id IN (SELECT channel_id FROM site_channel_bindings WHERE site_account_id=?) AND EXISTS (SELECT 1 FROM site_accounts WHERE id=? AND status='expired')`, time.UnixMilli(e.OccurredAt).Unix(), e.SiteAccountID, e.SiteAccountID); err != nil {
					return err
				}
			}
		}
		if e.CheckinBalance != nil {
			b := e.CheckinBalance
			result, err := s.execTx(ctx, tx, `UPDATE checkin_attempts SET balance_after=?,balance_delta=?,balance_currency=?,reward_text=CASE WHEN ?<>'' THEN ? ELSE reward_text END WHERE id=? AND site_account_id=? AND run_id=? AND attempt_no=? AND status IN ('success','already_checked')`, b.BalanceAfter, b.BalanceDelta, b.Currency, b.RewardText, b.RewardText, b.AttemptID, e.SiteAccountID, b.RunID, b.AttemptNo)
			if err != nil {
				return err
			}
			n, err := result.RowsAffected()
			if err != nil {
				return err
			}
			if n == 0 {
				return errors.New("checkin balance generation is not settled")
			}
		}
		if e.Task != nil {
			task := e.Task
			var siteID, accountID int64
			var status, resultRef, taskError string
			query := `SELECT COALESCE(site_id,0),COALESCE(site_account_id,0),status,result_ref,error FROM site_tasks WHERE id=?`
			if !s.IsSQLite() {
				query += " FOR UPDATE"
			}
			if err := s.queryRowTx(ctx, tx, query, task.ID).Scan(&siteID, &accountID, &status, &resultRef, &taskError); err != nil {
				return err
			}
			if siteID != e.SiteID || accountID != e.SiteAccountID {
				return errors.New("site outcome task target mismatch")
			}
			switch status {
			case "queued", "running", "unknown":
			case "partial":
				if taskError != "checkin_balance_pending" || resultRef != task.ResultRef {
					return errors.New("site outcome task partial result is final")
				}
			default:
				if status == task.Status && resultRef == task.ResultRef {
					return nil
				}
				return errors.New("site outcome task already has another terminal result")
			}
			if _, err := s.execTx(ctx, tx, `UPDATE site_tasks SET status=?,progress_json=?,result_ref=?,error=?,finished_at=? WHERE id=?`, task.Status, task.ProgressJSON, task.ResultRef, task.Error, e.OccurredAt, task.ID); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *SQLStore) recordSiteOutcomeTargetDeletion(ctx context.Context, tx *sql.Tx, accountID, siteID int64) error {
	query := `INSERT INTO site_outcome_target_tombstones(account_id,site_id,deleted_at) VALUES(?,?,?) ON CONFLICT(account_id,site_id) DO NOTHING`
	if s.IsMySQL() {
		query = `INSERT INTO site_outcome_target_tombstones(account_id,site_id,deleted_at) VALUES(?,?,?) ON DUPLICATE KEY UPDATE account_id=account_id`
	}
	if _, err := s.execTx(ctx, tx, query, accountID, siteID, siteNow()); err != nil {
		return fmt.Errorf("record site outcome target deletion: %w", err)
	}
	return nil
}

func (s *SQLStore) applyCheckinFact(ctx context.Context, tx *sql.Tx, e model.SiteOutcome) error {
	c := e.Checkin
	var accountID, runID int64
	var attemptNo int
	var currentStatus string
	query := `SELECT site_account_id,run_id,attempt_no,status FROM checkin_attempts WHERE id=?`
	if !s.IsSQLite() {
		query += " FOR UPDATE"
	}
	if err := s.queryRowTx(ctx, tx, query, c.AttemptID).Scan(&accountID, &runID, &attemptNo, &currentStatus); err != nil {
		return err
	}
	if accountID != e.SiteAccountID || runID != c.RunID || attemptNo != c.AttemptNo {
		return errors.New("stale checkin outcome generation")
	}
	updateAccountProjection := true
	if d := e.Decision; d != nil {
		currentDay, err := s.currentSiteCheckinDay(ctx, tx, e.SiteAccountID)
		if err != nil {
			return err
		}
		updateAccountProjection = currentDay == e.LocalDay
		var storedSource string
		var decidedAt int64
		err = s.queryRowTx(ctx, tx, `SELECT source,decided_at FROM site_checkin_decisions WHERE attempt_id=? AND attempt_no=?`, c.AttemptID, c.AttemptNo).Scan(&storedSource, &decidedAt)
		switch {
		case err == nil:
			if storedSource != d.Source || decidedAt != e.OccurredAt {
				return model.ErrSiteCheckinDecisionConflict
			}
		case errors.Is(err, sql.ErrNoRows):
			if currentStatus != "unknown" {
				return errors.New("checkin reconciliation requires unknown attempt")
			}
			if _, err := s.execTx(ctx, tx, `INSERT INTO site_checkin_decisions(attempt_id,attempt_no,site_account_id,local_day,source,decided_at) VALUES(?,?,?,?,?,?)`, c.AttemptID, c.AttemptNo, e.SiteAccountID, e.LocalDay, d.Source, e.OccurredAt); err != nil {
				return err
			}
		default:
			return err
		}
	}
	if _, err := s.execTx(ctx, tx, `UPDATE checkin_attempts SET status=?,reward_text=?,balance_before=?,balance_after=?,balance_delta=?,balance_currency=?,message=?,error_code=?,retry_after_at=?,finished_at=? WHERE id=?`, c.Status, c.RewardText, c.BalanceBefore, c.BalanceAfter, c.BalanceDelta, c.BalanceCurrency, c.Message, c.ErrorCode, c.RetryAfterAt, e.OccurredAt, c.AttemptID); err != nil {
		return err
	}
	runStatus := "failed"
	success, already, browser, unsupported, failed := 0, 0, 0, 0, 0
	switch c.Status {
	case "success":
		runStatus, success = "success", 1
	case "already_checked":
		runStatus, already = "success", 1
	case "browser_required":
		browser = 1
	case "unsupported":
		unsupported = 1
	case "unknown":
		runStatus = "unknown"
	case "cancelled":
		runStatus = "cancelled"
	default:
		failed = 1
	}
	if _, err := s.execTx(ctx, tx, `UPDATE checkin_runs SET status=?,success_count=?,already_count=?,browser_required_count=?,unsupported_count=?,failed_count=?,finished_at=?,last_error=? WHERE id=?`, runStatus, success, already, browser, unsupported, failed, e.OccurredAt, c.ErrorCode, c.RunID); err != nil {
		return err
	}
	// Failed/unknown attempts never advance the last confirmed check-in time.
	confirmed := c.Status == "success" || c.Status == "already_checked"
	if updateAccountProjection {
		if _, err := s.execTx(ctx, tx, `UPDATE site_accounts SET last_checkin_status=?,last_checkin_at=CASE WHEN ?=1 AND last_checkin_at<? THEN ? ELSE last_checkin_at END WHERE id=? AND last_checkin_at<=?`, c.Status, confirmed, e.OccurredAt, e.OccurredAt, e.SiteAccountID, e.OccurredAt); err != nil {
			return err
		}
	}
	return nil
}

func (s *SQLStore) currentSiteCheckinDay(ctx context.Context, tx *sql.Tx, accountID int64) (string, error) {
	var accountTimezone, siteTimezone string
	query := `SELECT COALESCE(a.timezone,''),COALESCE(s.timezone,'') FROM site_accounts a JOIN sites s ON s.id=a.site_id WHERE a.id=?`
	if !s.IsSQLite() {
		query += " FOR UPDATE"
	}
	if err := s.queryRowTx(ctx, tx, query, accountID).Scan(&accountTimezone, &siteTimezone); err != nil {
		return "", err
	}
	timezone := strings.TrimSpace(accountTimezone)
	if timezone == "" {
		timezone = strings.TrimSpace(siteTimezone)
	}
	if timezone == "" {
		timezone = "Asia/Shanghai"
	}
	location, err := time.LoadLocation(timezone)
	if err != nil {
		location = time.FixedZone(timezone, 8*60*60)
	}
	return time.Now().In(location).Format("2006-01-02"), nil
}
