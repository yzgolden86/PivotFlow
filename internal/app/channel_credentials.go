package app

import (
	"context"
	"sync"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/antigravityauth"
	"github.com/yzgolden86/PivotFlow/internal/codexauth"
	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/storage"
	"github.com/yzgolden86/PivotFlow/internal/util"
)

type channelCredentialError struct {
	Kind  string
	Saved bool
}

func (e *channelCredentialError) Error() string {
	switch e.Kind {
	case "unknown":
		return "OAuth 刷新结果未知；为避免重复兑换，请从上游重新认证并替换凭证"
	case "save_pending":
		return "OAuth 新凭证结果待保存；重试只补存已知结果，不会再次兑换"
	case "conflict":
		return "OAuth 凭证已被其他操作更改；旧刷新结果未覆盖，请重新读取当前渠道"
	case "metadata_pending":
		return "OAuth 凭证已保存，套餐、模型或项目元数据仍待恢复；请重试核对"
	default:
		return "OAuth 凭证恢复状态暂不可用，请稍后重试"
	}
}
func channelCredentialFailure(kind string) *channelCredentialError {
	return &channelCredentialError{Kind: kind, Saved: kind == "metadata_pending"}
}

// Unresolved exchanges bind the refresh token even when display/expiry is
// edited. A completed nonrotating token is reclaimable only from its known pair.
func channelCredentialGeneration(authType, payload string) (string, error) {
	return model.ChannelCredentialIdentity(authType, payload, true)
}
func channelCredentialSnapshot(authType, payload string) (string, error) {
	return model.ChannelCredentialIdentity(authType, payload, false)
}

type channelCredentialRecovery struct {
	store   storage.Store
	pending sync.Map
}

func (r *channelCredentialRecovery) read(ctx context.Context, id int64) (*model.Config, error) {
	readCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cfg, err := r.store.GetOAuthConfig(readCtx, id)
	if err != nil || cfg == nil {
		return nil, channelCredentialFailure("unavailable")
	}
	return cfg, nil
}
func channelCredentialOutcomeCovers(current, expected *model.ChannelCredentialExchange) bool {
	if current == nil || current.ChannelID != expected.ChannelID || current.Generation != expected.Generation || current.AttemptID != expected.AttemptID || current.AuthType != expected.AuthType || current.PreviousCredential != expected.PreviousCredential || current.PendingCredential != expected.PendingCredential {
		return false
	}
	if current.Status == expected.Status {
		return true
	}
	stages := map[string]int{"pending": 1, "saved": 2, "complete": 3}
	return stages[expected.Status] > 0 && stages[current.Status] > stages[expected.Status]
}

// Stored memory candidates are immutable. Status reads and other requests copy
// them before advancing their own view of the durable lifecycle.
func (r *channelCredentialRecovery) memoryCandidate(id int64) *model.ChannelCredentialExchange {
	if r == nil {
		return nil
	}
	if value, ok := r.pending.Load(id); ok {
		copy := *value.(*model.ChannelCredentialExchange)
		return &copy
	}
	return nil
}

func (r *channelCredentialRecovery) saveOutcome(ctx context.Context, e *model.ChannelCredentialExchange) error {
	for range 3 {
		saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		err := r.store.SaveChannelCredentialExchangeOutcome(saveCtx, e)
		cancel()
		if err == nil {
			return nil
		}
		readCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		current, readErr := r.store.GetChannelCredentialExchange(readCtx, e.ChannelID, e.Generation)
		stop()
		if readErr == nil && channelCredentialOutcomeCovers(current, e) {
			e.Status = current.Status
			return nil
		}
	}
	return channelCredentialFailure("save_pending")
}
func validateChannelCredentialExchange(e *model.ChannelCredentialExchange) error {
	if e == nil || e.ChannelID <= 0 || e.AttemptID == "" || (e.Status != "pending" && e.Status != "saved" && e.Status != "complete") {
		return channelCredentialFailure("unavailable")
	}
	for _, payload := range []string{e.PreviousCredential, e.PendingCredential} {
		switch e.AuthType {
		case model.AuthTypeCodexOAuth:
			if _, err := codexauth.ParseCredential([]byte(payload)); err != nil {
				return channelCredentialFailure("unavailable")
			}
		case model.AuthTypeAntigravityOAuth:
			if _, err := antigravityauth.ParseCredential([]byte(payload)); err != nil {
				return channelCredentialFailure("unavailable")
			}
		default:
			return channelCredentialFailure("unavailable")
		}
	}
	generation, err := channelCredentialGeneration(e.AuthType, e.PreviousCredential)
	if err != nil || generation != e.Generation {
		return channelCredentialFailure("unavailable")
	}
	return nil
}

func (r *channelCredentialRecovery) flush(ctx context.Context, e *model.ChannelCredentialExchange) (*model.Config, error) {
	if err := validateChannelCredentialExchange(e); err != nil {
		return nil, err
	}
	if e.Status == "pending" {
		if err := r.saveOutcome(ctx, e); err != nil {
			return nil, err
		}
	}
	candidateGeneration, err := channelCredentialSnapshot(e.AuthType, e.PendingCredential)
	if err != nil {
		return nil, channelCredentialFailure("unavailable")
	}
	for range 3 {
		cfg, err := r.read(context.WithoutCancel(ctx), e.ChannelID)
		if err != nil {
			continue
		}
		currentGeneration, _ := channelCredentialSnapshot(cfg.GetAuthType(), cfg.OAuthCredential)
		if cfg.GetAuthType() == e.AuthType && currentGeneration == candidateGeneration {
			e.Status = "saved"
			if err = r.saveOutcome(ctx, e); err != nil {
				return nil, err
			}
			r.pending.Delete(e.ChannelID)
			return cfg, nil
		}
		if cfg.GetAuthType() != e.AuthType || cfg.OAuthCredential != e.PreviousCredential || e.Status != "pending" {
			r.pending.Delete(e.ChannelID)
			return nil, channelCredentialFailure("conflict")
		}
		saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		_, _ = r.store.CompareAndSwapOAuthCredential(saveCtx, e.ChannelID, e.AuthType, e.PreviousCredential, e.PendingCredential)
		cancel()
		// Always read back; a failed acknowledgement is not a failed commit.
	}
	cfg, err := r.read(context.WithoutCancel(ctx), e.ChannelID)
	if err == nil && cfg.GetAuthType() == e.AuthType {
		currentGeneration, _ := channelCredentialSnapshot(e.AuthType, cfg.OAuthCredential)
		if currentGeneration == candidateGeneration {
			e.Status = "saved"
			if err = r.saveOutcome(ctx, e); err != nil {
				return nil, err
			}
			r.pending.Delete(e.ChannelID)
			return cfg, nil
		}
		if cfg.OAuthCredential != e.PreviousCredential {
			r.pending.Delete(e.ChannelID)
			return nil, channelCredentialFailure("conflict")
		}
	}
	return nil, channelCredentialFailure("save_pending")
}

// resolve may exchange only after an acknowledged durable claim. Every later
// owner must recover that same outcome or stop; clocks never reclaim uncertainty.
func (r *channelCredentialRecovery) resolve(ctx context.Context, id int64, authType string, force, allowExchange bool, needs func(string) (bool, error), exchange func(context.Context, string) (string, error)) (*model.Config, *model.ChannelCredentialExchange, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	cfg, err := r.read(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	if cfg.GetAuthType() != authType {
		return nil, nil, channelCredentialFailure("conflict")
	}
	if e := r.memoryCandidate(id); e != nil {
		readCtx, stop := context.WithTimeout(ctx, 3*time.Second)
		durable, readErr := r.store.GetChannelCredentialExchange(readCtx, id, e.Generation)
		stop()
		if readErr != nil || durable == nil {
			return nil, nil, channelCredentialFailure("unavailable")
		}
		if durable.AttemptID != e.AttemptID {
			// A confirmed nonrotating result may already have a newer durable
			// attempt. Old memory cannot write it or hide its recovery state.
			r.pending.Delete(id)
		} else {
			cfg, err = r.flush(ctx, e)
			return cfg, e, err
		}
	}
	readCtx, stop := context.WithTimeout(ctx, 3*time.Second)
	records, err := r.store.ListPendingChannelCredentialExchanges(readCtx, id)
	stop()
	if err != nil {
		return nil, nil, channelCredentialFailure("unavailable")
	}
	var recovery *model.ChannelCredentialExchange
	currentGeneration, err := channelCredentialGeneration(authType, cfg.OAuthCredential)
	if err != nil {
		return nil, nil, channelCredentialFailure("unavailable")
	}
	for _, record := range records {
		pendingGeneration, _ := channelCredentialSnapshot(record.AuthType, record.PendingCredential)
		currentSnapshot, _ := channelCredentialSnapshot(authType, cfg.OAuthCredential)
		if record.AuthType == authType && (record.PreviousCredential == cfg.OAuthCredential || pendingGeneration == currentSnapshot) {
			if recovery != nil {
				return nil, nil, channelCredentialFailure("unknown")
			}
			recovery = record
		}
	}
	if recovery != nil {
		cfg, err = r.flush(ctx, recovery)
		return cfg, recovery, err
	}
	if !allowExchange {
		readCtx, stop := context.WithTimeout(ctx, 3*time.Second)
		existing, readErr := r.store.GetChannelCredentialExchange(readCtx, id, currentGeneration)
		stop()
		if readErr != nil {
			return nil, nil, channelCredentialFailure("unavailable")
		}
		if existing != nil && existing.Status != "complete" {
			return nil, nil, channelCredentialFailure("unknown")
		}
		return cfg, nil, nil
	}
	needed, err := needs(cfg.OAuthCredential)
	if err != nil {
		return nil, nil, err
	}
	if !force && !needed {
		return cfg, nil, nil
	}
	readCtx, stop = context.WithTimeout(ctx, 3*time.Second)
	existing, err := r.store.GetChannelCredentialExchange(readCtx, id, currentGeneration)
	stop()
	if err != nil {
		return nil, nil, channelCredentialFailure("unavailable")
	}
	if existing != nil {
		known, _ := channelCredentialSnapshot(authType, existing.PendingCredential)
		current, _ := channelCredentialSnapshot(authType, cfg.OAuthCredential)
		if existing.Status != "complete" || known == "" || known != current {
			return nil, nil, channelCredentialFailure("unknown")
		}
	}
	e := &model.ChannelCredentialExchange{ChannelID: id, Generation: currentGeneration, AttemptID: util.NewUUIDv4(), AuthType: authType, Status: "started", PreviousCredential: cfg.OAuthCredential, AttemptedAt: time.Now().UnixMilli()}
	claimCtx, stop := context.WithTimeout(ctx, 3*time.Second)
	claimed, err := r.store.ClaimChannelCredentialExchange(claimCtx, e)
	stop()
	if err != nil {
		return nil, nil, channelCredentialFailure("unavailable")
	}
	if !claimed {
		return nil, nil, channelCredentialFailure("unknown")
	}
	exchangeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 25*time.Second)
	payload, exchangeErr := exchange(exchangeCtx, cfg.OAuthCredential)
	cancel()
	if exchangeErr != nil {
		e.Status = "unknown"
		_ = r.saveOutcome(ctx, e)
		return nil, nil, channelCredentialFailure("unknown")
	}
	e.Status = "pending"
	e.PendingCredential = payload
	candidate := *e
	r.pending.Store(id, &candidate)
	cfg, err = r.flush(ctx, e)
	return cfg, e, err
}
func (r *channelCredentialRecovery) finish(ctx context.Context, e *model.ChannelCredentialExchange) error {
	if e == nil {
		return nil
	}
	e.Status = "complete"
	if err := r.saveOutcome(ctx, e); err != nil {
		return channelCredentialFailure("metadata_pending")
	}
	return nil
}
