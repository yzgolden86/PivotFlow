package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/storage"
)

var errOAuthEditorConflict = errors.New("OAuth 凭证或模型配置已变化；当前草稿未保存，请重新核对配置")

// An opaque revision protects only this OAuth lifecycle's credential/model
// scope. It is never a credential or a general channel configuration version.
func oauthEditorModelRevision(cfg *model.Config) string {
	if cfg == nil || !cfg.UsesOAuth() {
		return ""
	}
	identity, err := channelCredentialSnapshot(cfg.GetAuthType(), cfg.OAuthCredential)
	if err != nil {
		return ""
	}
	encoded, _ := json.Marshal(struct {
		Identity  string
		Models    []model.ModelEntry
		Scheduled string
	}{identity, cfg.ModelEntries, cfg.ScheduledCheckModel})
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}

func updateOAuthEditorConfig(ctx context.Context, st storage.Store, id int64, expected string, next *model.Config) (*model.Config, error) {
	var result *model.Config
	err := storage.WithConfigurationTransaction(ctx, st, func(txCtx context.Context, tx storage.Store) error {
		current, err := tx.GetOAuthConfig(txCtx, id)
		if err != nil {
			return err
		}
		revision := oauthEditorModelRevision(current)
		if revision == "" || expected != revision {
			return errOAuthEditorConflict
		}
		result, err = tx.UpdateConfig(txCtx, id, next)
		return err
	})
	if storage.IsConfigurationCacheDegraded(err) {
		return result, nil
	}
	return result, err
}
