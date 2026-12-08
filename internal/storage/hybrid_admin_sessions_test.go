package storage

import (
	"context"
	"strings"
	"testing"

	"github.com/yzgolden86/PivotFlow/internal/model"
)

func TestR05HybridAdminStateSharesLocalSessionAuthority(t *testing.T) {
	local := createTestSQLiteStore(t)
	primary := createTestSQLiteStore(t)
	hybrid := NewHybridStore(local, primary)
	t.Cleanup(func() { _ = hybrid.Close() })
	ctx := context.Background()
	localState := model.AdminSessionState{Generation: strings.Repeat("a", 64), PasswordHash: "local-synthetic-verifier"}
	primaryState := model.AdminSessionState{Generation: strings.Repeat("b", 64), PasswordHash: "primary-synthetic-verifier"}
	if ok, err := local.CompareAndSwapAdminSessionState(ctx, "", localState); err != nil || !ok {
		t.Fatalf("initialize local state: %v", err)
	}
	if ok, err := primary.CompareAndSwapAdminSessionState(ctx, "", primaryState); err != nil || !ok {
		t.Fatalf("initialize primary state: %v", err)
	}
	got, exists, err := hybrid.GetAdminSessionState(ctx)
	if err != nil || !exists || got != localState {
		t.Fatalf("hybrid used wrong session authority: exists=%v err=%v", exists, err)
	}
	next := localState
	next.Generation = strings.Repeat("c", 64)
	if ok, err := hybrid.CompareAndSwapAdminSessionState(ctx, localState.Generation, next); err != nil || !ok {
		t.Fatalf("hybrid revoke CAS: %v", err)
	}
	got, _, err = primary.GetAdminSessionState(ctx)
	if err != nil || got != primaryState {
		t.Fatal("local revocation was routed to unrelated configuration primary")
	}
	got, _, err = local.GetAdminSessionState(ctx)
	if err != nil || got != next {
		t.Fatal("local revocation generation was not stored")
	}
	settings, err := hybrid.ListAllSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, setting := range settings {
		if strings.Contains(setting.Value, "synthetic-verifier") || setting.Key == "admin_session_state" {
			t.Fatal("private session verifier leaked to exported settings")
		}
	}
}
