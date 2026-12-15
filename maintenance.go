package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/yzgolden86/PivotFlow/internal/app"
	"github.com/yzgolden86/PivotFlow/internal/storage"
)

type maintenanceMode string

const (
	maintenanceCheck         maintenanceMode = "check"
	maintenanceMigrate       maintenanceMode = "migrate"
	maintenanceRestoreVerify maintenanceMode = "restore-verify"
)

type maintenanceFlags struct {
	Mode             maintenanceMode
	BillingBatchSize int
	RecoverySetPath  string
	SQLitePath       string
	BillingPath      string
	OutcomePath      string
	SnapshotDir      string
}

type maintenancePlan struct {
	Mode                 maintenanceMode
	OpenStore            bool
	RunMigrations        bool
	VerifyIntegrity      bool
	VerifyRecoverySet    bool
	BillingBatchSize     int
	AllowPartialContinue bool
	StartHTTP            bool
	StartScheduler       bool
	StartWebhooks        bool
	StartWebDAV          bool
	StartUpstream        bool
}

func parseMaintenanceCommand(args []string) (maintenanceFlags, error) {
	flags := maintenanceFlags{BillingBatchSize: 100}
	seen := make(map[string]bool)
	for index := 0; index < len(args); index++ {
		arg := args[index]
		name, inline, hasInline := strings.Cut(arg, "=")
		if seen[name] {
			return flags, fmt.Errorf("duplicate maintenance argument %s", name)
		}
		seen[name] = true
		value := func() (string, error) {
			if hasInline {
				if strings.TrimSpace(inline) == "" {
					return "", fmt.Errorf("%s requires a non-empty value", name)
				}
				return inline, nil
			}
			if index+1 >= len(args) {
				return "", fmt.Errorf("%s requires a value", arg)
			}
			index++
			if strings.TrimSpace(args[index]) == "" || strings.HasPrefix(args[index], "--") {
				return "", fmt.Errorf("%s requires a non-empty value", name)
			}
			return args[index], nil
		}
		switch name {
		case "--check", "--migrate-only", "--restore-verify":
			if flags.Mode != "" || hasInline {
				return flags, errors.New("exactly one maintenance mode is required")
			}
			flags.Mode = map[string]maintenanceMode{"--check": maintenanceCheck, "--migrate-only": maintenanceMigrate, "--restore-verify": maintenanceRestoreVerify}[name]
		case "--billing-batch":
			raw, err := value()
			if err != nil {
				return flags, err
			}
			batch, convErr := strconv.Atoi(raw)
			if convErr != nil || batch < 1 || batch > 1000 {
				return flags, errors.New("--billing-batch must be between 1 and 1000")
			}
			flags.BillingBatchSize = batch
		case "--recovery-set", "--sqlite-path", "--billing-journal", "--outcome-journal", "--snapshot-dir":
			path, err := value()
			if err != nil {
				return flags, err
			}
			if strings.TrimSpace(path) == "" {
				return flags, errors.New("--recovery-set requires a non-empty path")
			}
			switch name {
			case "--recovery-set":
				flags.RecoverySetPath = path
			case "--sqlite-path":
				flags.SQLitePath = path
			case "--billing-journal":
				flags.BillingPath = path
			case "--outcome-journal":
				flags.OutcomePath = path
			case "--snapshot-dir":
				flags.SnapshotDir = path
			}
		default:
			return flags, fmt.Errorf("unknown maintenance argument %q", arg)
		}
	}
	if flags.Mode == "" {
		return flags, errors.New("a maintenance mode is required: --check, --migrate-only, or --restore-verify")
	}
	if flags.Mode == maintenanceRestoreVerify && flags.RecoverySetPath == "" {
		return flags, errors.New("--restore-verify requires --recovery-set")
	}
	if seen["--billing-batch"] && flags.Mode != maintenanceMigrate {
		return flags, errors.New("--billing-batch requires --migrate-only")
	}
	if seen["--recovery-set"] && flags.Mode != maintenanceRestoreVerify {
		return flags, errors.New("--recovery-set requires --restore-verify")
	}
	if flags.Mode == maintenanceRestoreVerify {
		for _, name := range []string{"--sqlite-path", "--billing-journal", "--outcome-journal", "--snapshot-dir"} {
			if seen[name] {
				return flags, fmt.Errorf("%s is unrelated to --restore-verify", name)
			}
		}
	}
	return flags, nil
}

func buildMaintenancePlan(flags maintenanceFlags) maintenancePlan {
	plan := maintenancePlan{
		Mode: flags.Mode, OpenStore: flags.Mode != maintenanceRestoreVerify, RunMigrations: flags.Mode == maintenanceMigrate, VerifyIntegrity: true,
		BillingBatchSize: flags.BillingBatchSize,
	}
	switch flags.Mode {
	case maintenanceMigrate:
		plan.AllowPartialContinue = true
	case maintenanceRestoreVerify:
		plan.VerifyRecoverySet = true
	}
	return plan
}

func runMaintenanceCommand(ctx context.Context, flags maintenanceFlags, output io.Writer) int {
	fail := func(step string, err error) int {
		_ = json.NewEncoder(output).Encode(map[string]any{"mode": flags.Mode, "ok": false, "steps": maintenanceFailureSteps(map[string]error{step: err})})
		return 1
	}
	if err := storage.ValidateOfflineSQLiteEnvironment(); err != nil {
		return fail("offline mode", err)
	}
	if flags.Mode == maintenanceRestoreVerify {
		report, err := app.VerifyRecoverySetFile(ctx, flags.RecoverySetPath)
		_ = json.NewEncoder(output).Encode(report)
		if err != nil {
			return fail("verify recovery set", err)
		}
		return 0
	}
	if flags.Mode != maintenanceCheck && flags.Mode != maintenanceMigrate {
		return fail("arguments", errors.New("unsupported maintenance mode"))
	}
	primary := strings.TrimSpace(flags.SQLitePath)
	if primary == "" {
		primary = strings.TrimSpace(os.Getenv("SQLITE_PATH"))
	}
	if primary == "" {
		return fail("arguments", errors.New("offline maintenance requires --sqlite-path or SQLITE_PATH; no default database is opened"))
	}
	resolve := func(explicit, env, name string) string {
		if explicit != "" {
			return explicit
		}
		if path := strings.TrimSpace(os.Getenv(env)); path != "" {
			return path
		}
		return filepath.Join(filepath.Dir(primary), name)
	}
	billing := resolve(flags.BillingPath, "PIVOTFLOW_BILLING_JOURNAL_PATH", "billing-pending.db")
	outcome := resolve(flags.OutcomePath, "PIVOTFLOW_SITE_OUTCOME_JOURNAL_PATH", "site-outcomes.db")
	report, err := app.RunOfflineMaintenance(ctx, app.OfflineMaintenanceOptions{
		PrimaryPath: primary, BillingPath: billing, OutcomePath: outcome,
		Migrate: flags.Mode == maintenanceMigrate, BatchSize: flags.BillingBatchSize,
		SnapshotDir: flags.SnapshotDir,
	})
	if encodeErr := json.NewEncoder(output).Encode(report); encodeErr != nil {
		return 1
	}
	if err != nil {
		return fail("offline maintenance", err)
	}
	if flags.Mode == maintenanceCheck && flags.SnapshotDir != "" {
		capture, err := app.CaptureOfflineRecoverySet(ctx, primary, billing, outcome, flags.SnapshotDir)
		_ = json.NewEncoder(output).Encode(capture)
		if err != nil {
			return fail("capture recovery set", err)
		}
	}
	return 0
}

func maintenanceFailureSteps(failures map[string]error) []string {
	steps := make([]string, 0, len(failures))
	for step, err := range failures {
		steps = append(steps, fmt.Sprintf("%s: %v", step, err))
	}
	sort.Strings(steps)
	return append(steps, "do not start normal service; fix the named step, restore from an isolated clone, and rerun the same maintenance command")
}
