package sql

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"time"

	mysqlDriver "github.com/go-sql-driver/mysql"
	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/site/credential"
)

func (s *SQLStore) GetOAuthConfig(ctx context.Context, id int64) (*model.Config, error) {
	return s.GetConfig(ctx, id)
}

func (s *SQLStore) ClaimChannelCredentialExchange(ctx context.Context, v *model.ChannelCredentialExchange) (bool, error) {
	if v == nil || v.ChannelID <= 0 || len(v.Generation) != 64 || v.AttemptID == "" || v.PreviousCredential == "" || s.credentialCipher == nil {
		return false, errors.New("channel credential recovery is locked")
	}
	var raw, auth string
	err := s.QueryRowContext(ctx, `SELECT COALESCE(oauth_credential,''),auth_type FROM channels WHERE id=?`, v.ChannelID).Scan(&raw, &auth)
	if err != nil {
		return false, err
	}
	current, err := s.openSecret(raw)
	if err != nil {
		return false, err
	}
	if current != v.PreviousCredential || auth != v.AuthType || auth == model.AuthTypeAPIKey {
		return false, nil
	}
	existing, err := s.GetChannelCredentialExchange(ctx, v.ChannelID, v.Generation)
	if err != nil {
		return false, err
	}
	if existing != nil {
		known, identityErr := model.ChannelCredentialIdentity(auth, existing.PendingCredential, false)
		currentIdentity, currentErr := model.ChannelCredentialIdentity(auth, current, false)
		if existing.Status != "complete" || identityErr != nil || currentErr != nil || known != currentIdentity {
			return false, nil
		}
		sealed, err := s.sealSecret(v.PreviousCredential)
		if err != nil {
			return false, err
		}
		result, err := s.ExecContext(ctx, `UPDATE channel_credential_exchanges SET attempt_id=?,status='started',previous_ciphertext=?,pending_ciphertext='',attempted_at=? WHERE channel_id=? AND generation=? AND status='complete' AND attempt_id=? AND EXISTS(SELECT 1 FROM channels WHERE id=? AND auth_type=? AND oauth_credential=?)`, v.AttemptID, sealed, v.AttemptedAt, v.ChannelID, v.Generation, existing.AttemptID, v.ChannelID, auth, raw)
		if err != nil {
			return false, err
		}
		count, err := result.RowsAffected()
		return count == 1, err
	}
	sealed, err := s.sealSecret(v.PreviousCredential)
	if err != nil {
		return false, err
	}
	query := `INSERT INTO channel_credential_exchanges(channel_id,generation,attempt_id,auth_type,status,previous_ciphertext,pending_ciphertext,attempted_at) SELECT ?,?,?,?,'started',?,'',? FROM channels WHERE id=? AND auth_type=? AND oauth_credential=?`
	if !s.IsMySQL() {
		query += ` ON CONFLICT(channel_id,generation) DO NOTHING`
	}
	result, err := s.ExecContext(ctx, query, v.ChannelID, v.Generation, v.AttemptID, v.AuthType, sealed, v.AttemptedAt, v.ChannelID, auth, raw)
	if err != nil {
		var duplicate *mysqlDriver.MySQLError
		if s.IsMySQL() && errors.As(err, &duplicate) && duplicate.Number == 1062 {
			return false, nil
		}
		return false, err
	}
	count, err := result.RowsAffected()
	return count == 1, err
}
func (s *SQLStore) decodeChannelExchange(v *model.ChannelCredentialExchange) error {
	if s.credentialCipher == nil {
		return errors.New("channel credential recovery is locked")
	}
	if !credential.IsSealed(v.PreviousCredential) || (v.PendingCredential != "" && !credential.IsSealed(v.PendingCredential)) {
		return errors.New("invalid encrypted channel recovery payload")
	}
	var err error
	v.PreviousCredential, err = s.openSecret(v.PreviousCredential)
	if err != nil {
		return err
	}
	v.PendingCredential, err = s.openSecret(v.PendingCredential)
	return err
}
func (s *SQLStore) GetChannelCredentialExchange(ctx context.Context, id int64, generation string) (*model.ChannelCredentialExchange, error) {
	v := &model.ChannelCredentialExchange{ChannelID: id, Generation: generation}
	err := s.QueryRowContext(ctx, `SELECT attempt_id,auth_type,status,previous_ciphertext,pending_ciphertext,attempted_at FROM channel_credential_exchanges WHERE channel_id=? AND generation=?`, id, generation).Scan(&v.AttemptID, &v.AuthType, &v.Status, &v.PreviousCredential, &v.PendingCredential, &v.AttemptedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err = s.decodeChannelExchange(v); err != nil {
		return nil, err
	}
	return v, nil
}
func (s *SQLStore) ListPendingChannelCredentialExchanges(ctx context.Context, id int64) ([]*model.ChannelCredentialExchange, error) {
	rows, err := s.QueryContext(ctx, `SELECT generation,attempt_id,auth_type,status,previous_ciphertext,pending_ciphertext,attempted_at FROM channel_credential_exchanges WHERE channel_id=? AND status IN ('pending','saved') ORDER BY attempted_at DESC,generation`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	result := make([]*model.ChannelCredentialExchange, 0)
	for rows.Next() {
		v := &model.ChannelCredentialExchange{ChannelID: id}
		if err = rows.Scan(&v.Generation, &v.AttemptID, &v.AuthType, &v.Status, &v.PreviousCredential, &v.PendingCredential, &v.AttemptedAt); err != nil {
			return nil, err
		}
		if err = s.decodeChannelExchange(v); err != nil {
			return nil, err
		}
		result = append(result, v)
	}
	return result, rows.Err()
}
func (s *SQLStore) SaveChannelCredentialExchangeOutcome(ctx context.Context, v *model.ChannelCredentialExchange) error {
	if v == nil || s.credentialCipher == nil {
		return errors.New("channel credential recovery is locked")
	}
	previous := "started"
	switch v.Status {
	case "pending", "unknown":
	case "saved":
		previous = "pending"
	case "complete":
		previous = "saved"
	default:
		return errors.New("invalid channel credential outcome")
	}
	if v.Status != "unknown" && v.PendingCredential == "" {
		return errors.New("missing channel credential outcome")
	}
	var raw, status, attempt string
	if err := s.QueryRowContext(ctx, `SELECT pending_ciphertext,status,attempt_id FROM channel_credential_exchanges WHERE channel_id=? AND generation=?`, v.ChannelID, v.Generation).Scan(&raw, &status, &attempt); err != nil {
		return err
	}
	if raw != "" && !credential.IsSealed(raw) {
		return errors.New("invalid encrypted channel recovery payload")
	}
	existing, err := s.openSecret(raw)
	if err != nil {
		return err
	}
	if attempt != v.AttemptID || (status != previous && status != v.Status) || (existing != "" && existing != v.PendingCredential) {
		return errors.New("channel credential outcome conflict")
	}
	if status == v.Status && existing == v.PendingCredential {
		return nil
	}
	sealed, err := s.sealSecret(v.PendingCredential)
	if err != nil {
		return err
	}
	result, err := s.ExecContext(ctx, `UPDATE channel_credential_exchanges SET status=?,pending_ciphertext=? WHERE channel_id=? AND generation=? AND attempt_id=? AND status=? AND pending_ciphertext=?`, v.Status, sealed, v.ChannelID, v.Generation, v.AttemptID, status, raw)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil || count > 0 {
		return err
	}
	current, err := s.GetChannelCredentialExchange(ctx, v.ChannelID, v.Generation)
	if err == nil && current != nil && current.AttemptID == v.AttemptID && current.Status == v.Status && current.PendingCredential == v.PendingCredential {
		return nil
	}
	if err != nil {
		return err
	}
	return errors.New("channel credential outcome conflict")
}

func (s *SQLStore) CompareAndSwapOAuthCredential(ctx context.Context, id int64, authType, previous, next string) (bool, error) {
	if next == "" || s.credentialCipher == nil {
		return false, errors.New("channel credential recovery is locked")
	}
	var raw, auth string
	if err := s.QueryRowContext(ctx, `SELECT COALESCE(oauth_credential,''),auth_type FROM channels WHERE id=?`, id).Scan(&raw, &auth); err != nil {
		return false, err
	}
	current, err := s.openSecret(raw)
	if err != nil {
		return false, err
	}
	if auth != authType || current != previous {
		return false, nil
	}
	sealed, err := s.sealSecret(next)
	if err != nil {
		return false, err
	}
	result, err := s.ExecContext(ctx, `UPDATE channels SET oauth_credential=?,updated_at=? WHERE id=? AND auth_type=? AND oauth_credential=?`, sealed, timeToUnix(time.Now()), id, authType, raw)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count == 1, err
}
func (s *SQLStore) CompareAndSwapOAuthModels(ctx context.Context, previous *model.Config, next []model.ModelEntry, scheduled string) (bool, error) {
	if previous == nil {
		return false, errors.New("missing channel model snapshot")
	}
	changed := false
	err := s.WithTransaction(ctx, func(tx *sql.Tx) error {
		changed = false
		var raw, auth, currentScheduled string
		err := s.queryRowTx(ctx, tx, `SELECT COALESCE(oauth_credential,''),auth_type,scheduled_check_model FROM channels WHERE id=?`, previous.ID).Scan(&raw, &auth, &currentScheduled)
		if err != nil {
			return err
		}
		payload, err := s.openSecret(raw)
		if err != nil {
			return err
		}
		if payload != previous.OAuthCredential || auth != previous.GetAuthType() || currentScheduled != previous.ScheduledCheckModel {
			return nil
		}
		// Conditional no-op obtains the row's write lock before reading the models.
		result, err := s.execTx(ctx, tx, `UPDATE channels SET scheduled_check_model=scheduled_check_model WHERE id=? AND auth_type=? AND oauth_credential=? AND scheduled_check_model=?`, previous.ID, auth, raw, currentScheduled)
		if err != nil {
			return err
		}
		if count, err := result.RowsAffected(); err != nil {
			return err
		} else if count == 0 {
			if !s.IsMySQL() {
				return nil
			}
			// MySQL without CLIENT_FOUND_ROWS also reports zero for a matched
			// no-op. A locking current read distinguishes that from a lost
			// credential predicate; a repeatable-read snapshot cannot do so.
			var lockedRaw, lockedAuth, lockedScheduled string
			if err := s.queryRowTx(ctx, tx, `SELECT COALESCE(oauth_credential,''),auth_type,scheduled_check_model FROM channels WHERE id=? FOR UPDATE`, previous.ID).Scan(&lockedRaw, &lockedAuth, &lockedScheduled); err != nil {
				return err
			}
			if lockedRaw != raw || lockedAuth != auth || lockedScheduled != currentScheduled {
				return nil
			}
		}
		rows, err := tx.QueryContext(ctx, s.q(`SELECT model,redirect_model,disabled FROM channel_models WHERE channel_id=? ORDER BY created_at,model`), previous.ID)
		if err != nil {
			return err
		}
		entries := make([]model.ModelEntry, 0)
		for rows.Next() {
			var entry model.ModelEntry
			if err = rows.Scan(&entry.Model, &entry.RedirectModel, &entry.Disabled); err != nil {
				_ = rows.Close()
				return err
			}
			entries = append(entries, entry)
		}
		rowErr := rows.Err()
		closeErr := rows.Close()
		if rowErr != nil {
			return rowErr
		}
		if closeErr != nil {
			return closeErr
		}
		if !reflect.DeepEqual(entries, previous.ModelEntries) && (len(entries) != 0 || len(previous.ModelEntries) != 0) {
			return nil
		}
		if err = s.saveModelEntriesTx(ctx, tx, previous.ID, next); err != nil {
			return err
		}
		_, err = s.execTx(ctx, tx, `UPDATE channels SET scheduled_check_model=?,updated_at=?,config_revision=config_revision+1 WHERE id=?`, scheduled, timeToUnix(time.Now()), previous.ID)
		if err != nil {
			return err
		}
		changed = true
		return nil
	})
	return changed, err
}
