package sql

import (
	"context"
	"database/sql"
	"errors"
	"strconv"

	"github.com/yzgolden86/PivotFlow/internal/model"
)

// ClaimSiteCheckinRecovery fixes the first accepted reconciliation for an
// unknown attempt. SQLite reserves its writer before reading so concurrent
// instances cannot both observe an unclaimed attempt.
func (s *SQLStore) ClaimSiteCheckinRecovery(ctx context.Context, attemptID int64, attemptNo int, siteAccountID int64, localDay, source string, now int64) (*model.SiteCheckinRecoveryClaim, error) {
	if attemptID <= 0 || attemptNo <= 0 || siteAccountID <= 0 || localDay == "" || now <= 0 || (source != "operator" && source != "upstream_status") {
		return nil, errors.New("invalid site checkin recovery claim")
	}
	claim := &model.SiteCheckinRecoveryClaim{
		AttemptID:     attemptID,
		SiteAccountID: siteAccountID,
		AttemptNo:     attemptNo,
		LocalDay:      localDay,
		Source:        source,
		DecidedAt:     now,
	}
	err := s.WithTransaction(ctx, func(tx *sql.Tx) error {
		if s.IsSQLite() {
			if _, err := s.execTx(ctx, tx, `UPDATE site_accounts SET id=id WHERE id=?`, siteAccountID); err != nil {
				return err
			}
		}
		var storedAccountID int64
		var storedRunID int64
		var storedAttemptNo int
		var status, storedDay string
		query := `SELECT site_account_id,run_id,attempt_no,status,local_day FROM checkin_attempts WHERE id=?`
		if !s.IsSQLite() {
			query += " FOR UPDATE"
		}
		if err := s.queryRowTx(ctx, tx, query, attemptID).Scan(&storedAccountID, &storedRunID, &storedAttemptNo, &status, &storedDay); err != nil {
			return err
		}
		if storedAccountID != siteAccountID || storedAttemptNo != attemptNo || storedDay != localDay {
			return model.ErrSiteCheckinDecisionConflict
		}
		claim.SiteAccountID = storedAccountID
		claim.RunID = storedRunID
		claim.AttemptNo = storedAttemptNo
		claim.LocalDay = storedDay

		var decisionAccountID int64
		var decisionDay, storedSource string
		var decidedAt int64
		err := s.queryRowTx(ctx, tx, `SELECT site_account_id,local_day,source,decided_at FROM site_checkin_decisions WHERE attempt_id=? AND attempt_no=?`, attemptID, attemptNo).Scan(&decisionAccountID, &decisionDay, &storedSource, &decidedAt)
		if err == nil {
			if decisionAccountID != siteAccountID || decisionDay != localDay || storedSource != source {
				return model.ErrSiteCheckinDecisionConflict
			}
			claim.DecidedAt = decidedAt
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if status != "unknown" {
			return model.ErrSiteCheckinSettled
		}
		if _, err := s.execTx(ctx, tx, `INSERT INTO site_checkin_decisions(attempt_id,attempt_no,site_account_id,local_day,source,decided_at) VALUES(?,?,?,?,?,?)`, attemptID, attemptNo, siteAccountID, localDay, source, now); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return claim, nil
}

// ListUnreplayedSiteCheckinDecisions selects only decisions whose stable event
// has no receipt. The event ID format is the same one used by the HTTP handler.
func (s *SQLStore) ListUnreplayedSiteCheckinDecisions(ctx context.Context) ([]model.SiteCheckinRecoveryReplay, error) {
	query := `SELECT d.attempt_id,d.attempt_no,d.site_account_id,a.run_id,d.local_day,d.source,d.decided_at,
		COALESCE(a.task_id,''),COALESCE(s.id,0),COALESCE(a.reward_text,''),a.balance_before,COALESCE(a.balance_currency,''),
		COALESCE(r.status,''),COALESCE(t.status,'')
		FROM site_checkin_decisions d
		JOIN checkin_attempts a ON a.id=d.attempt_id
		JOIN checkin_runs r ON r.id=a.run_id
		JOIN site_accounts ac ON ac.id=d.site_account_id
		JOIN sites s ON s.id=ac.site_id
		LEFT JOIN site_tasks t ON t.id=a.task_id
		WHERE NOT EXISTS (SELECT 1 FROM site_outcome_receipts o WHERE o.id='decision:' || CAST(d.attempt_id AS CHAR) || ':' || CAST(d.attempt_no AS CHAR) || ':' || d.source)
		ORDER BY d.decided_at,d.attempt_id`
	if s.IsMySQL() {
		query = `SELECT d.attempt_id,d.attempt_no,d.site_account_id,a.run_id,d.local_day,d.source,d.decided_at,
			COALESCE(a.task_id,''),COALESCE(s.id,0),COALESCE(a.reward_text,''),a.balance_before,COALESCE(a.balance_currency,''),
			COALESCE(r.status,''),COALESCE(t.status,'')
			FROM site_checkin_decisions d
			JOIN checkin_attempts a ON a.id=d.attempt_id
			JOIN checkin_runs r ON r.id=a.run_id
			JOIN site_accounts ac ON ac.id=d.site_account_id
			JOIN sites s ON s.id=ac.site_id
			LEFT JOIN site_tasks t ON t.id=a.task_id
			WHERE NOT EXISTS (SELECT 1 FROM site_outcome_receipts o WHERE o.id=CONCAT('decision:',d.attempt_id,':',d.attempt_no,':',d.source))
			ORDER BY d.decided_at,d.attempt_id`
	}
	rows, err := s.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var events []model.SiteCheckinRecoveryReplay
	for rows.Next() {
		var item model.SiteCheckinRecoveryReplay
		if err := rows.Scan(&item.AttemptID, &item.AttemptNo, &item.SiteAccountID, &item.RunID, &item.LocalDay, &item.Source, &item.DecidedAt,
			&item.TaskID, &item.SiteID, &item.RewardText, &item.BalanceBefore, &item.BalanceCurrency, &item.RunStatus, &item.TaskStatus); err != nil {
			return nil, err
		}
		events = append(events, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return events, nil
}

// SiteCheckinRecoveryEventID is shared by the handler and startup replay.
func SiteCheckinRecoveryEventID(attemptID int64, attemptNo int, source string) string {
	return "decision:" + strconv.FormatInt(attemptID, 10) + ":" + strconv.Itoa(attemptNo) + ":" + source
}
