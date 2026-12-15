package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/yzgolden86/PivotFlow/internal/accounting"
	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/site/outcome"
	"github.com/yzgolden86/PivotFlow/internal/storage"
	sqlstore "github.com/yzgolden86/PivotFlow/internal/storage/sql"
)

type OfflineMaintenanceOptions struct {
	PrimaryPath string
	BillingPath string
	OutcomePath string
	SnapshotDir string
	Migrate     bool
	BatchSize   int
}

type OfflineMaintenanceReport struct {
	Verified              bool              `json:"verified"`
	Migrated              bool              `json:"migrated"`
	SnapshotPath          string            `json:"snapshot_path,omitempty"`
	Snapshots             map[string]string `json:"snapshots,omitempty"`
	ReportPath            string            `json:"report_path,omitempty"`
	BillingJournalPresent bool              `json:"billing_journal_present"`
	OutcomeJournalPresent bool              `json:"outcome_journal_present"`
	BillingProcessed      int               `json:"billing_processed"`
	BillingDeletedTokens  int               `json:"billing_deleted_tokens"`
	BillingPending        int64             `json:"billing_pending"`
	OutcomePending        int64             `json:"outcome_pending"`
	OutcomeProcessed      int               `json:"outcome_processed"`
	OutcomeDeletedTargets int               `json:"outcome_deleted_targets"`
	ContinueRequired      bool              `json:"continue_required"`
	Step                  string            `json:"step"`
	Failure               string            `json:"failure,omitempty"`
}

func RunOfflineMaintenance(ctx context.Context, options OfflineMaintenanceOptions) (report OfflineMaintenanceReport, returnedErr error) {
	defer func() {
		report.ContinueRequired = report.BillingPending > 0 || report.OutcomePending > 0
		if returnedErr != nil {
			report.Failure = "offline maintenance failed at " + report.Step + "; retain snapshots and rerun on an isolated copy"
		}
		if report.ReportPath != "" {
			payload, err := json.MarshalIndent(report, "", "  ")
			if err == nil {
				err = os.WriteFile(report.ReportPath, append(payload, '\n'), 0o600)
			}
			if err != nil {
				returnedErr = errors.Join(returnedErr, fmt.Errorf("save offline maintenance report: %w", err))
			}
		}
	}()
	report.Step = "validate local paths"
	if err := storage.ValidateOfflineSQLiteEnvironment(); err != nil {
		return report, err
	}
	if options.BatchSize == 0 {
		options.BatchSize = 100
	}
	if options.BatchSize < 1 || options.BatchSize > 1000 {
		return report, errors.New("billing batch size must be between 1 and 1000")
	}
	if err := validateOfflineMaintenancePaths(options.PrimaryPath, options.BillingPath, options.OutcomePath); err != nil {
		return report, err
	}
	if err := storage.ValidateOfflineSQLitePath(options.PrimaryPath); err != nil {
		return report, err
	}
	if options.Migrate {
		report.Step = "acquire primary and journal instance locks"
		release, err := storage.AcquireInstanceLocks(ctx, options.PrimaryPath, options.BillingPath, options.OutcomePath)
		if err != nil {
			return report, err
		}
		defer func() { returnedErr = errors.Join(returnedErr, release()) }()
	}
	db, err := storage.OpenOfflineSQLite(ctx, options.PrimaryPath, !options.Migrate)
	if err != nil {
		return report, err
	}
	defer func() { _ = db.Close() }()
	report.Step = "verify primary integrity"
	if err := storage.VerifyOfflineIntegrity(ctx, db); err != nil {
		return report, err
	}
	report.Step = "verify existing credential key"
	if err := storage.VerifyOfflineCredentials(ctx, db, options.PrimaryPath); err != nil {
		return report, err
	}
	report.Step = "inspect existing journals"
	report.BillingJournalPresent, report.BillingPending, err = inspectOfflineJournal(ctx, options.BillingPath, false)
	if err != nil {
		return report, err
	}
	report.OutcomeJournalPresent, report.OutcomePending, err = inspectOfflineJournal(ctx, options.OutcomePath, true)
	if err != nil {
		return report, err
	}
	if options.Migrate {
		report.Step = "snapshot before migration"
		dir := options.SnapshotDir
		if dir == "" {
			dir, err = os.MkdirTemp(filepath.Dir(options.PrimaryPath), filepath.Base(options.PrimaryPath)+".maintenance-")
		} else {
			err = os.Mkdir(dir, 0o700)
		}
		if err != nil {
			return report, fmt.Errorf("create unique snapshot directory (explicit destination must not exist): %w", err)
		}
		dir, err = filepath.Abs(dir)
		if err != nil {
			return report, err
		}
		report.ReportPath = filepath.Join(dir, "maintenance-report.json")
		report.Snapshots = make(map[string]string)
		for _, item := range []struct {
			name, source string
			present      bool
		}{
			{"primary", options.PrimaryPath, true},
			{"billing", options.BillingPath, report.BillingJournalPresent},
			{"outcome", options.OutcomePath, report.OutcomeJournalPresent},
		} {
			if !item.present {
				continue
			}
			destination := filepath.Join(dir, item.name+".db")
			if err := storage.SnapshotOfflineSQLite(ctx, item.source, destination); err != nil {
				return report, fmt.Errorf("snapshot %s: %w", item.name, err)
			}
			report.Snapshots[item.name] = destination
			if item.name == "primary" {
				report.SnapshotPath = destination
			}
		}
		report.Step = "migrate SQLite schema and channel credentials"
		if err := storage.MigrateOfflineSQLite(ctx, db, options.PrimaryPath); err != nil {
			return report, err
		}
		report.Migrated = true
		if report.BillingJournalPresent {
			report.Step = "replay one billing batch"
			journal, err := accounting.Open(options.BillingPath)
			if err != nil {
				return report, errors.New("open existing billing journal failed; snapshot retained")
			}
			defer func() { _ = journal.Close() }()
			events, err := journal.Pending(ctx, options.BatchSize)
			if err != nil {
				return report, errors.New("read billing batch failed; journal retained")
			}
			store := sqlstore.NewSQLStore(db, "sqlite")
			for _, event := range events {
				if err := store.ApplyTokenSettlement(ctx, event); err != nil {
					if !errors.Is(err, model.ErrAuthTokenNotFound) {
						return report, errors.New("apply billing settlement failed; unacknowledged journal events retained for retry")
					}
					report.BillingDeletedTokens++
				}
				if err := journal.Ack(ctx, event.ID); err != nil {
					return report, errors.New("acknowledge billing settlement failed; durable receipt makes retry idempotent")
				}
				report.BillingProcessed++
				report.BillingPending--
			}
			report.BillingPending, err = journal.Count(ctx)
			if err != nil {
				return report, errors.New("count remaining billing events failed")
			}
		}
		if report.OutcomeJournalPresent {
			report.Step = "replay one site outcome batch"
			journal, err := outcome.Open(options.OutcomePath)
			if err != nil {
				return report, errors.New("open existing site outcome journal failed; snapshot retained")
			}
			defer func() { _ = journal.Close() }()
			events, err := journal.Pending(ctx, options.BatchSize)
			if err != nil {
				return report, errors.New("read site outcome batch failed; journal retained")
			}
			store := sqlstore.NewSQLStore(db, "sqlite")
			for _, event := range events {
				if err := store.ApplySiteOutcome(ctx, event); err != nil {
					return report, errors.New("apply site outcome failed; unacknowledged events retained for retry")
				}
				var deleted int
				if err := db.QueryRowContext(ctx, `SELECT CASE WHEN EXISTS(SELECT 1 FROM site_accounts a JOIN sites s ON s.id=a.site_id WHERE a.id=? AND a.site_id=? AND (a.deleted_at<>0 OR s.deleted_at<>0)) OR EXISTS(SELECT 1 FROM site_outcome_target_tombstones WHERE account_id=? AND site_id=? AND deleted_at>0) THEN 1 ELSE 0 END`, event.SiteAccountID, event.SiteID, event.SiteAccountID, event.SiteID).Scan(&deleted); err != nil {
					return report, errors.New("inspect applied site outcome target failed; journal retained for retry")
				}
				if err := journal.Ack(ctx, event); err != nil {
					return report, errors.New("acknowledge site outcome failed; durable receipt makes retry idempotent")
				}
				report.OutcomeProcessed++
				report.OutcomeDeletedTargets += deleted
				report.OutcomePending--
			}
			report.OutcomePending, err = journal.Count(ctx)
			if err != nil {
				return report, errors.New("count remaining site outcomes failed")
			}
		}
	}
	report.Step = "verify final schema and credentials"
	if err := storage.VerifyOfflineSQLite(ctx, db); err != nil {
		return report, err
	}
	if err := storage.VerifyOfflineCredentials(ctx, db, options.PrimaryPath); err != nil {
		return report, err
	}
	report.ContinueRequired = report.BillingPending > 0 || report.OutcomePending > 0
	report.Verified = true
	report.Step = "complete"
	return report, nil
}

func validateOfflineMaintenancePaths(paths ...string) error {
	for index, path := range paths {
		if strings.TrimSpace(path) == "" {
			return errors.New("offline maintenance requires explicit primary and journal filesystem paths")
		}
		if path == ":memory:" || strings.HasPrefix(strings.ToLower(path), "file:") || strings.Contains(path, "://") {
			return errors.New("offline maintenance does not accept URI or memory database paths")
		}
		absolute, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		for _, other := range paths[:index] {
			otherAbsolute, err := filepath.Abs(other)
			if err != nil {
				return err
			}
			same := absolute == otherAbsolute || (os.PathSeparator == '\\' && strings.EqualFold(absolute, otherAbsolute))
			if info, err := os.Stat(path); err == nil {
				if otherInfo, err := os.Stat(other); err == nil {
					same = same || os.SameFile(info, otherInfo)
				}
			}
			if same {
				return errors.New("offline primary, billing and outcome files must be distinct")
			}
		}
	}
	return nil
}

func inspectOfflineJournal(ctx context.Context, path string, outcome bool) (bool, int64, error) {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return false, 0, nil
	} else if err != nil {
		return false, 0, err
	}
	db, err := storage.OpenOfflineSQLite(ctx, path, true)
	if err != nil {
		return true, 0, err
	}
	defer func() { _ = db.Close() }()
	if err := storage.VerifyOfflineIntegrity(ctx, db); err != nil {
		return true, 0, err
	}
	table := "pending_events"
	query := "SELECT count(*) FROM pending_events"
	if outcome {
		table = "site_outcome_events"
		query = "SELECT count(*) FROM site_outcome_events WHERE acknowledged=0"
	}
	var foreign int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' AND name NOT IN (?, 'journal_health')`, table).Scan(&foreign); err != nil || foreign != 0 {
		return true, 0, errors.New("journal path belongs to an incompatible database")
	}
	var count int64
	if err := db.QueryRowContext(ctx, query).Scan(&count); err != nil {
		return true, 0, errors.New("existing journal has an incompatible schema; no replacement was created")
	}
	return true, count, nil
}
