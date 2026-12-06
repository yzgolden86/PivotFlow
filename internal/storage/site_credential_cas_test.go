package storage

import (
	"context"
	"testing"
)

func TestSiteCredentialCompareAndSwapRejectsOldGeneration(t *testing.T) {
	store, id := dailyBalanceTestStore(t)
	cas, ok := store.(interface {
		CompareAndSwapSiteAccountCredential(context.Context, int64, string, string, string, string) (bool, error)
	})
	if !ok {
		t.Fatal("credential generation CAS is unavailable")
	}
	ctx := context.Background()
	before, err := store.GetSiteAccount(ctx, id)
	if err != nil {
		t.Fatal("could not read fixture")
	}
	written, err := cas.CompareAndSwapSiteAccountCredential(ctx, id, before.CredentialCiphertext, before.CredentialType, "synthetic-next", "test")
	if err != nil || !written {
		t.Fatal("current generation was not accepted")
	}
	written, err = cas.CompareAndSwapSiteAccountCredential(ctx, id, before.CredentialCiphertext, before.CredentialType, "synthetic-stale", "test")
	if err != nil || written {
		t.Fatal("stale generation was not rejected")
	}
	after, err := store.GetSiteAccount(ctx, id)
	if err != nil || after.CredentialCiphertext != "synthetic-next" || after.Enabled != before.Enabled || after.AutoRefresh != before.AutoRefresh || after.Status != before.Status {
		t.Fatal("credential CAS changed unrelated fields or lost the newer generation")
	}
	if err := store.DeleteSiteAccount(ctx, id); err != nil {
		t.Fatal("could not delete fixture")
	}
	if written, err := cas.CompareAndSwapSiteAccountCredential(ctx, id, "synthetic-next", before.CredentialType, "synthetic-resurrection", "test"); err != nil || written {
		t.Fatal("credential CAS accepted a deleted account")
	}
}
