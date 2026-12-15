package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/site/outcome"
)

// SiteOutcomeJournalPath is bootstrap configuration, independent of any tenant
// or HTTP request. It always names a persistent file distinct from other stores.
func SiteOutcomeJournalPath() (string, error) {
	path := strings.TrimSpace(os.Getenv("PIVOTFLOW_SITE_OUTCOME_JOURNAL_PATH"))
	primary := strings.TrimSpace(os.Getenv("SQLITE_PATH"))
	if primary == "" {
		primary = filepath.Join("data", "pivotflow.db")
	}
	uri := primary == ":memory:" || strings.HasPrefix(strings.ToLower(primary), "file:")
	if uri && path == "" {
		return "", errors.New("set PIVOTFLOW_SITE_OUTCOME_JOURNAL_PATH to a persistent file with URI/in-memory SQLite")
	}
	if path == "" {
		path = filepath.Join(filepath.Dir(primary), "site-outcomes.db")
	}
	if err := validateSiteOutcomePath(path, primary, os.Getenv("PIVOTFLOW_BILLING_JOURNAL_PATH")); err != nil {
		return "", err
	}
	return path, nil
}

func validateSiteOutcomePath(path string, others ...string) error {
	if path == "" || path == ":memory:" || strings.HasPrefix(strings.ToLower(path), "file:") {
		return errors.New("site outcome journal requires a persistent filesystem path")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	for _, other := range others {
		if strings.TrimSpace(other) == "" || other == ":memory:" || strings.HasPrefix(strings.ToLower(other), "file:") {
			continue
		}
		otherAbs, err := filepath.Abs(other)
		if err != nil {
			return err
		}
		same := absolute == otherAbs
		if os.PathSeparator == '\\' {
			same = strings.EqualFold(absolute, otherAbs)
		}
		info, statErr := os.Stat(absolute)
		if statErr == nil {
			if otherInfo, otherErr := os.Stat(otherAbs); otherErr == nil {
				same = same || os.SameFile(info, otherInfo)
			}
		}
		if same {
			return errors.New("site outcome journal must be separate from primary, replica and billing files")
		}
	}
	return nil
}

// EnableDurableSiteOutcomes is called before serving HTTP. NewServer keeps the
// site scheduler dormant until this replay and unknown-result recovery finish.
func (s *Server) EnableDurableSiteOutcomes(path string) error {
	if s.siteControl == nil {
		return errors.New("site control unavailable")
	}
	if s.siteControl.outcomes != nil {
		return errors.New("site outcomes already enabled")
	}
	if err := validateSiteOutcomePath(path, os.Getenv("SQLITE_PATH"), os.Getenv("PIVOTFLOW_BILLING_JOURNAL_PATH")); err != nil {
		return err
	}
	journal, err := outcome.Open(path)
	if err != nil {
		return fmt.Errorf("open site outcome journal: %w", err)
	}
	service := newSiteOutcomeService(s.store, journal)
	service.startupPending = true
	s.siteControl.outcomes = service
	ctx, cancel := context.WithTimeout(s.baseCtx, 10*time.Second)
	err = service.bootstrap(ctx)
	cancel()
	if err == nil {
		s.startSiteScheduler()
	}
	service.start(s.baseCtx, &s.wg, func() { s.startSiteScheduler() })
	return err
}
