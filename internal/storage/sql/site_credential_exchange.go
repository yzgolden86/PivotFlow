package sql

import (
	"context"
	"database/sql"
	"errors"

	mysqlDriver "github.com/go-sql-driver/mysql"
	"github.com/yzgolden86/PivotFlow/internal/model"
)

func (s *SQLStore) GetSiteCredentialExchange(ctx context.Context, accountID int64, generation string) (*model.SiteCredentialExchange, error) {
	v := &model.SiteCredentialExchange{AccountID: accountID, Generation: generation}
	err := s.QueryRowContext(ctx, `SELECT attempt_id,status,previous_ciphertext,pending_ciphertext,credential_type,key_version,error_code,attempted_at,retry_after FROM site_credential_exchanges WHERE site_account_id=? AND generation=?`, accountID, generation).Scan(&v.AttemptID, &v.Status, &v.PreviousCiphertext, &v.PendingCiphertext, &v.CredentialType, &v.KeyVersion, &v.ErrorCode, &v.AttemptedAt, &v.RetryAfter)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return v, err
}

func (s *SQLStore) ListUnresolvedSiteCredentialExchanges(ctx context.Context, accountID int64, previousCiphertext string) ([]*model.SiteCredentialExchange, error) {
	rows, err := s.QueryContext(ctx, `SELECT generation,attempt_id,status,previous_ciphertext,pending_ciphertext,credential_type,key_version,error_code,attempted_at,retry_after FROM site_credential_exchanges WHERE site_account_id=? AND previous_ciphertext=? AND status IN ('started','unknown','pending') AND EXISTS (SELECT 1 FROM site_accounts WHERE id=? AND credential_ciphertext=? AND deleted_at=0) ORDER BY attempted_at,generation`, accountID, previousCiphertext, accountID, previousCiphertext)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	result := make([]*model.SiteCredentialExchange, 0)
	for rows.Next() {
		v := &model.SiteCredentialExchange{AccountID: accountID}
		if err := rows.Scan(&v.Generation, &v.AttemptID, &v.Status, &v.PreviousCiphertext, &v.PendingCiphertext, &v.CredentialType, &v.KeyVersion, &v.ErrorCode, &v.AttemptedAt, &v.RetryAfter); err != nil {
			return nil, err
		}
		result = append(result, v)
	}
	return result, rows.Err()
}

func (s *SQLStore) ClaimSiteCredentialExchange(ctx context.Context, v *model.SiteCredentialExchange) (bool, error) {
	if v == nil || v.AccountID <= 0 || v.Generation == "" || v.AttemptID == "" || v.PreviousCiphertext == "" {
		return false, errors.New("invalid credential exchange claim")
	}
	// Only an explicit rate-limit rejection can be retried, after its persisted
	// cooldown. Started/unknown and pending generations are never reclaimed.
	result, err := s.ExecContext(ctx, `UPDATE site_credential_exchanges SET attempt_id=?,status='started',previous_ciphertext=?,credential_type=?,key_version=?,attempted_at=?,retry_after=0,error_code='' WHERE site_account_id=? AND generation=? AND status='rejected' AND retry_after<=? AND EXISTS (SELECT 1 FROM site_accounts WHERE id=? AND credential_ciphertext=? AND deleted_at=0)`, v.AttemptID, v.PreviousCiphertext, v.CredentialType, v.KeyVersion, v.AttemptedAt, v.AccountID, v.Generation, v.AttemptedAt, v.AccountID, v.PreviousCiphertext)
	if err != nil {
		return false, err
	}
	if n, err := result.RowsAffected(); err != nil || n > 0 {
		return n > 0, err
	}
	query := `INSERT INTO site_credential_exchanges(site_account_id,generation,attempt_id,status,previous_ciphertext,pending_ciphertext,credential_type,key_version,error_code,attempted_at,retry_after) SELECT ?,?,?,'started',?,'',?,?,'',?,0 FROM site_accounts WHERE id=? AND credential_ciphertext=? AND deleted_at=0`
	if !s.IsMySQL() {
		query += ` ON CONFLICT(site_account_id,generation) DO NOTHING`
	}
	result, err = s.ExecContext(ctx, query, v.AccountID, v.Generation, v.AttemptID, v.PreviousCiphertext, v.CredentialType, v.KeyVersion, v.AttemptedAt, v.AccountID, v.PreviousCiphertext)
	if err != nil {
		var duplicate *mysqlDriver.MySQLError
		if s.IsMySQL() && errors.As(err, &duplicate) && duplicate.Number == 1062 {
			return false, nil
		}
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}

func (s *SQLStore) SaveSiteCredentialExchangeOutcome(ctx context.Context, v *model.SiteCredentialExchange) error {
	if v == nil || (v.Status != "pending" && v.Status != "unknown" && v.Status != "rejected") || (v.Status == "pending" && v.PendingCiphertext == "") {
		return errors.New("invalid credential exchange outcome")
	}
	result, err := s.ExecContext(ctx, `UPDATE site_credential_exchanges SET status=?,pending_ciphertext=?,credential_type=?,key_version=?,error_code=?,retry_after=? WHERE site_account_id=? AND generation=? AND attempt_id=? AND (status='started' OR status=?)`, v.Status, v.PendingCiphertext, v.CredentialType, v.KeyVersion, v.ErrorCode, v.RetryAfter, v.AccountID, v.Generation, v.AttemptID, v.Status)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n > 0 {
		return err
	}
	// MySQL may report zero for a repeated acknowledged identical update.
	latest, err := s.GetSiteCredentialExchange(ctx, v.AccountID, v.Generation)
	if err != nil {
		return err
	}
	if latest != nil && latest.AttemptID == v.AttemptID && latest.Status == v.Status && latest.PendingCiphertext == v.PendingCiphertext {
		return nil
	}
	return errors.New("credential exchange outcome conflict")
}

func (s *SQLStore) RecordSiteCredentialRefreshAttempt(ctx context.Context, id, attemptedAt int64, status, errorCode string) error {
	_, err := s.ExecContext(ctx, `UPDATE site_accounts SET last_refresh_at=?,last_refresh_status=?,last_error=? WHERE id=? AND deleted_at=0 AND last_refresh_at<=?`, attemptedAt, status, errorCode, id, attemptedAt)
	return err
}
