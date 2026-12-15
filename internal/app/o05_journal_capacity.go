package app

import (
	"errors"
	"strings"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/monitoring"
)

var errJournalCapacityBlocked = errors.New("journal capacity blocked")

type journalCapacityStats struct {
	Enabled            bool                      `json:"enabled"`
	State              string                    `json:"state"`
	AdmissionOpen      bool                      `json:"admission_open"`
	FreeBytes          uint64                    `json:"free_bytes"`
	WarningFreeBytes   uint64                    `json:"warning_free_bytes"`
	CriticalFreeBytes  uint64                    `json:"critical_free_bytes"`
	Pending            int64                     `json:"pending"`
	PendingBytes       uint64                    `json:"pending_bytes"`
	MaxPendingBytes    uint64                    `json:"max_pending_bytes"`
	OldestPendingAgeMS int64                     `json:"oldest_pending_age_ms"`
	Operation          monitoring.OperationStats `json:"operation"`
}

type journalCapacityGuard struct {
	Enabled           bool
	FreeBytes         uint64
	WarningFreeBytes  uint64
	CriticalFreeBytes uint64
	Pending           int64
	PendingBytes      uint64
	MaxPendingBytes   uint64
	OldestPendingAt   int64
	Operation         monitoring.OperationMonitor
}

func (g *journalCapacityGuard) admit() error {
	if !g.Enabled {
		return nil
	}
	if g.FreeBytes <= g.CriticalFreeBytes || (g.MaxPendingBytes > 0 && g.PendingBytes >= g.MaxPendingBytes) {
		return errJournalCapacityBlocked
	}
	return nil
}

func persistAcceptedJournalEvent(persist func() error) error {
	return persist()
}

func (g *journalCapacityGuard) stats(now time.Time) journalCapacityStats {
	stats := journalCapacityStats{Enabled: g.Enabled, State: "disabled", AdmissionOpen: true,
		FreeBytes: g.FreeBytes, WarningFreeBytes: g.WarningFreeBytes, CriticalFreeBytes: g.CriticalFreeBytes,
		Pending: g.Pending, PendingBytes: g.PendingBytes, MaxPendingBytes: g.MaxPendingBytes,
		Operation: g.Operation.Snapshot()}
	if !g.Enabled {
		return stats
	}
	if g.OldestPendingAt > 0 && g.Pending > 0 {
		stats.OldestPendingAgeMS = max(0, now.UnixMilli()-g.OldestPendingAt)
	}
	stats.AdmissionOpen = g.admit() == nil
	switch {
	case !stats.AdmissionOpen:
		stats.State = "critical"
	case g.FreeBytes <= g.WarningFreeBytes || (g.MaxPendingBytes > 0 && g.PendingBytes*2 >= g.MaxPendingBytes) || stats.OldestPendingAgeMS > time.Minute.Milliseconds():
		stats.State = "warning"
	default:
		stats.State = "healthy"
	}
	return stats
}

type journalArchiveBinding struct {
	ReplayWatermark  string
	BackupGeneration string
}

func (b journalArchiveBinding) validate() error {
	if strings.TrimSpace(b.ReplayWatermark) == "" || strings.TrimSpace(b.BackupGeneration) == "" {
		return errors.New("journal archive requires a replay watermark and backup generation")
	}
	if !strings.Contains(b.ReplayWatermark, ":") {
		return errors.New("archive watermark must identify a stable replay position")
	}
	return nil
}
