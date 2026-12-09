package storage

import (
	"context"
	"strings"
	"testing"

	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/site/credential"
)

func TestR06HybridOAuthAlwaysReadsPrimaryAndMirrorsTransactionalCAS(t *testing.T) {
	ctx := context.Background()
	primary := createTestSQLiteStore(t)
	replica := createTestSQLiteStore(t)
	hybrid := NewHybridStore(replica, primary)
	t.Cleanup(func() { _ = hybrid.Close() })
	cipher, _ := credential.New([]byte(strings.Repeat("J", 32)), "r06-hybrid")
	if err := primary.ConfigureCredentialCipher(ctx, cipher); err != nil {
		t.Fatal(err)
	}
	if err := replica.ConfigureCredentialCipher(ctx, cipher); err != nil {
		t.Fatal(err)
	}
	cfg, err := primary.CreateConfig(ctx, &model.Config{Name: "hybrid", AuthType: model.AuthTypeCodexOAuth, OAuthCredential: "primary-credential", URLs: model.ChannelURLs{{URL: "http://127.0.0.1"}}, ModelEntries: []model.ModelEntry{{Model: "a"}}})
	if err != nil {
		t.Fatal(err)
	}
	local := cfg.Clone()
	local.OAuthCredential = "replica-stale"
	if _, err = replica.CreateConfig(ctx, local); err != nil {
		t.Fatal(err)
	}
	got, err := hybrid.GetOAuthConfig(ctx, cfg.ID)
	if err != nil || got.OAuthCredential != "primary-credential" {
		t.Fatal("renewal used stale replica")
	}
	err = WithConfigurationTransaction(ctx, hybrid, func(ctx context.Context, st Store) error {
		ok, err := st.CompareAndSwapOAuthCredential(ctx, cfg.ID, model.AuthTypeCodexOAuth, "primary-credential", "primary-new")
		if err == nil && !ok {
			t.Error("transaction CAS rejected expected credential")
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err = replica.GetConfig(ctx, cfg.ID)
	if err != nil || got.OAuthCredential != "primary-new" {
		t.Error("transactional OAuth CAS omitted replica change set")
	}
	before, err := primary.GetOAuthConfig(ctx, cfg.ID)
	if err != nil {
		t.Fatal(err)
	}
	err = WithConfigurationTransaction(ctx, hybrid, func(ctx context.Context, st Store) error {
		changed, err := st.CompareAndSwapOAuthModels(ctx, before, []model.ModelEntry{{Model: "b", Disabled: true}}, "b")
		if err == nil && !changed {
			t.Error("transaction model CAS rejected expected snapshot")
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err = replica.GetConfig(ctx, cfg.ID)
	if err != nil || got.ScheduledCheckModel != "b" || len(got.ModelEntries) != 1 || got.ModelEntries[0].Model != "b" || !got.ModelEntries[0].Disabled {
		t.Error("transactional OAuth model CAS omitted replica change set")
	}
	if err := primary.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := hybrid.GetOAuthConfig(ctx, cfg.ID); err == nil {
		t.Fatal("primary error silently fell back to replica for renewal")
	}
}
