package app

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/storage"
)

type o06ReplicationStore struct {
	storage.Store
	gap storage.HybridReplicationStats
}

func (s *o06ReplicationStore) StorageRuntimeStats() model.StorageRuntimeStats {
	return model.StorageRuntimeStats{Mode: "hybrid", Primary: "mysql"}
}

func (s *o06ReplicationStore) HybridReplicationGap() storage.HybridReplicationStats {
	return s.gap
}

func TestO06HybridReplicationGapVisibleInRuntimeHealth(t *testing.T) {
	store := &o06ReplicationStore{gap: storage.HybridReplicationStats{
		Enabled:               true,
		GapCount:              2,
		OldestMissingAt:       time.Now().Add(-time.Minute),
		OutboxPending:         2,
		DurableCursor:         storage.HybridReplicationCursor{Lane: "request_traces", Position: "o06-ack"},
		SettlementSeparate:    true,
		LocalHistoryAuthority: true,
	}}
	s := &Server{store: store}
	snapshot := s.collectRuntimeMetrics(time.Now())
	if snapshot.HybridReplication.GapCount != 2 || snapshot.HybridReplication.OutboxPending != 2 {
		t.Fatalf("hybrid replication gap not exposed: %+v", snapshot.HybridReplication)
	}
	if !snapshot.HybridReplication.SettlementSeparate || !snapshot.HybridReplication.LocalHistoryAuthority {
		t.Fatalf("local authority/settlement boundary changed: %+v", snapshot.HybridReplication)
	}
	found := false
	for _, component := range snapshot.Health.Components {
		if component.ID != "hybrid_replication" {
			continue
		}
		found = true
		if component.State != "warning" || component.Reason != "replication_gap" {
			t.Fatalf("gap component state=%s reason=%s", component.State, component.Reason)
		}
	}
	if !found {
		t.Fatal("missing hybrid_replication health component")
	}
	if strings.Contains(wrapRuntimeSnapshotForTest(t, snapshot), "o06-ack") {
		t.Fatal("raw cursor leaked through runtime snapshot")
	}
}

func wrapRuntimeSnapshotForTest(t *testing.T, snapshot runtimeMetricsSnapshot) string {
	t.Helper()
	payload, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatalf("marshal runtime snapshot: %v", err)
	}
	return string(payload)
}

func TestO06UnavailableRecoveryStateIsNotHealthy(t *testing.T) {
	s := &Server{store: &o06ReplicationStore{gap: storage.HybridReplicationStats{Enabled: true, StateUnavailable: true}}}
	snapshot := s.collectRuntimeMetrics(time.Now())
	for _, component := range snapshot.Health.Components {
		if component.ID == "hybrid_replication" {
			if component.State != "unknown" {
				t.Fatalf("unavailable recovery state reported %q", component.State)
			}
			return
		}
	}
	t.Fatal("missing hybrid replication component")
}

func TestO06EmptyGapHasZeroTimestamp(t *testing.T) {
	s := &Server{store: &o06ReplicationStore{gap: storage.HybridReplicationStats{Enabled: true}}}
	snapshot := s.collectRuntimeMetrics(time.Now())
	if snapshot.HybridReplication.OldestMissingAt != 0 {
		t.Fatalf("empty gap exposes invalid timestamp: %d", snapshot.HybridReplication.OldestMissingAt)
	}
}
