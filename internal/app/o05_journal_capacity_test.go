package app

import (
	"errors"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/monitoring"
)

func TestO05JournalCapacityBlocksAdmissionBeforeDiskExhaustion(t *testing.T) {
	guard := journalCapacityGuard{
		Enabled:   true,
		FreeBytes: 900, WarningFreeBytes: 1000, CriticalFreeBytes: 500,
		PendingBytes: 80, MaxPendingBytes: 100,
	}
	stats := guard.stats(time.Now())
	if stats.State != "warning" || !stats.AdmissionOpen {
		t.Fatalf("near-full disk should warn without dropping accepted work: %+v", stats)
	}
	if err := guard.admit(); err != nil {
		t.Fatalf("warning state should still admit bounded work: %v", err)
	}

	guard.FreeBytes, guard.PendingBytes = 400, 99
	stats = guard.stats(time.Now())
	if stats.State != "critical" || stats.AdmissionOpen || !errors.Is(guard.admit(), errJournalCapacityBlocked) {
		t.Fatalf("critical state must stop new admission: stats=%+v err=%v", stats, guard.admit())
	}

	guard.FreeBytes, guard.PendingBytes = 2000, 0
	stats = guard.stats(time.Now())
	if stats.State != "healthy" || !stats.AdmissionOpen {
		t.Fatalf("capacity recovery did not reopen admission: %+v", stats)
	}
}

func TestO05JournalCapacityReportsBacklogBytesAndAge(t *testing.T) {
	now := time.Now()
	guard := journalCapacityGuard{Enabled: true, FreeBytes: 10_000, PendingBytes: 700, MaxPendingBytes: 1000,
		Pending: 5, OldestPendingAt: now.Add(-90 * time.Second).UnixMilli()}
	stats := guard.stats(now)
	if stats.Pending != 5 || stats.PendingBytes != 700 || stats.OldestPendingAgeMS < 89_000 {
		t.Fatalf("backlog observations missing or stale: %+v", stats)
	}
	if stats.State != "warning" {
		t.Fatalf("large backlog should be visible as warning: %+v", stats)
	}
}

func TestO05ArchiveBindingKeepsReplayWatermarkAndGeneration(t *testing.T) {
	archive := journalArchiveBinding{ReplayWatermark: "settlement:1700000000000", BackupGeneration: "gen-2026-12-11"}
	if err := archive.validate(); err != nil {
		t.Fatalf("valid archive binding rejected: %v", err)
	}
	for _, tc := range []struct {
		name  string
		value journalArchiveBinding
	}{
		{"missing watermark", journalArchiveBinding{BackupGeneration: "gen"}},
		{"missing generation", journalArchiveBinding{ReplayWatermark: "settlement:1"}},
		{"date only watermark", journalArchiveBinding{ReplayWatermark: "2026-12-11", BackupGeneration: "gen"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.value.validate(); err == nil {
				t.Fatal("archive binding without replay identity was accepted")
			}
		})
	}
}

func TestO05RuntimeMetricsExposeJournalCapacityHealth(t *testing.T) {
	server := newInMemoryServer(t)
	server.journalCapacity = journalCapacityGuard{Enabled: true, FreeBytes: 10_000, WarningFreeBytes: 2000, CriticalFreeBytes: 500, MaxPendingBytes: 2000}
	snapshot := server.collectRuntimeMetrics(time.Now())
	if snapshot.JournalCapacity.State != "healthy" || !snapshot.JournalCapacity.AdmissionOpen {
		t.Fatalf("journal capacity missing from runtime metrics: %+v", snapshot.JournalCapacity)
	}
	found := false
	for _, component := range snapshot.Health.Components {
		if component.ID == "journal_capacity" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("journal capacity health component is missing")
	}
}

func TestO05AcceptedWorkSurvivesCriticalAdmission(t *testing.T) {
	guard := journalCapacityGuard{Enabled: true, FreeBytes: 100, CriticalFreeBytes: 500, PendingBytes: 99, MaxPendingBytes: 100}
	if err := guard.admit(); !errors.Is(err, errJournalCapacityBlocked) {
		t.Fatalf("critical guard did not block: %v", err)
	}
	if err := persistAcceptedJournalEvent(func() error {
		if guard.PendingBytes >= guard.MaxPendingBytes {
			return errJournalCapacityBlocked
		}
		guard.PendingBytes++
		return nil
	}); err != nil {
		t.Fatalf("accepted result was rejected during critical state: %v", err)
	}
	if guard.PendingBytes != 100 {
		t.Fatalf("accepted result was not counted in backlog: pending=%d free=%d", guard.PendingBytes, guard.FreeBytes)
	}
}

func TestO05OperationStatsRemainSeparateFromCapacity(t *testing.T) {
	var monitor monitoring.OperationMonitor
	finish := monitor.Begin()
	finish(errors.New("remote unavailable"))
	guard := journalCapacityGuard{Enabled: true, FreeBytes: 10_000, WarningFreeBytes: 2000, CriticalFreeBytes: 500}
	stats := guard.stats(time.Now())
	if stats.Operation.Failed != 0 || monitor.Snapshot().Failed != 1 {
		t.Fatalf("capacity stats mixed with unrelated operation failures: %+v", stats)
	}
}

func TestO05CriticalGuardStopsBillingAdmission(t *testing.T) {
	server := newInMemoryServer(t)
	if err := server.EnableDurableBilling(t.TempDir() + "/o05-journal.db"); err != nil {
		t.Fatal(err)
	}
	context, _ := newTestContext(t, newRequest("GET", "/health", nil))
	release, ok := server.acquireBillingForHTTP(context)
	if !ok {
		t.Fatal("clean billing state did not admit work")
	}
	release()
	server.journalCapacity = journalCapacityGuard{Enabled: true, FreeBytes: 100, CriticalFreeBytes: 500}
	context, _ = newTestContext(t, newRequest("GET", "/health", nil))
	_, ok = server.acquireBillingForHTTP(context)
	if ok {
		t.Fatal("critical capacity guard allowed a new billing admission")
	}
}
