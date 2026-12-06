package sql

import (
	"context"
	"errors"
	"strings"
)

func (s *SQLStore) CompareAndSwapSiteAccountCredential(ctx context.Context, id int64, previousCiphertext, credentialType, ciphertext, keyVersion string) (bool, error) {
	if strings.TrimSpace(ciphertext) == "" || strings.TrimSpace(keyVersion) == "" {
		return false, errors.New("credential payload is required")
	}
	result, err := s.ExecContext(ctx, `UPDATE site_accounts SET credential_type=?,credential_ciphertext=?,credential_key_version=?,updated_at=? WHERE id=? AND credential_ciphertext=? AND deleted_at=0`, strings.TrimSpace(credentialType), ciphertext, strings.TrimSpace(keyVersion), siteNow(), id, previousCiphertext)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	return affected == 1, err
}
