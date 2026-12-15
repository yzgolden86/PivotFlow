package app

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"sync"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/site/provider"
	"github.com/yzgolden86/PivotFlow/internal/storage"
	"github.com/yzgolden86/PivotFlow/internal/storage/sql"
)

var errSiteOutcomePending = errors.New("site_outcome_pending")
var errSiteOutcomeUnavailable = errors.New("site_outcome_unavailable")

const siteOutcomeWriteTimeout = 3 * time.Second

type siteOutcomeJournal interface {
	Append(context.Context, model.SiteOutcome) error
	Pending(context.Context, int) ([]model.SiteOutcome, error)
	Ack(context.Context, model.SiteOutcome) error
	Count(context.Context) (int64, error)
	Check(context.Context) error
	Close() error
}

// siteOutcomeService owns immutable known results until both independent stores
// confirm them. Retrying this service has no provider/client dependency.
type siteOutcomeService struct {
	store          storage.Store
	journal        siteOutcomeJournal
	mu             sync.Mutex
	volatile       map[string]model.SiteOutcome
	startupPending bool
}

func newSiteOutcomeService(store storage.Store, journal siteOutcomeJournal) *siteOutcomeService {
	return &siteOutcomeService{store: store, journal: journal, volatile: make(map[string]model.SiteOutcome)}
}

func (s *siteOutcomeService) record(e model.SiteOutcome) error {
	payload, _, err := e.Payload()
	if err != nil {
		return err
	}
	// Payload bytes, rather than a shallow copy, separate caller-owned pointers.
	var immutable model.SiteOutcome
	if err := json.Unmarshal(payload, &immutable); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, ok := s.volatile[e.ID]; ok {
		_, a, _ := old.Payload()
		_, b, _ := e.Payload()
		if a != b {
			return model.ErrSiteOutcomeConflict
		}
	}
	s.volatile[e.ID] = immutable
	ctx, cancel := context.WithTimeout(context.Background(), siteOutcomeWriteTimeout)
	defer cancel()
	return s.flushLocked(ctx)
}

func (s *siteOutcomeService) apply(ctx context.Context, e model.SiteOutcome) error {
	err := s.store.ApplySiteOutcome(ctx, e)
	if err != nil {
		// A commit error may be a lost acknowledgement. Read primary receipt
		// with a new bounded context so cancellation cannot hide its commit.
		receiptCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), siteOutcomeWriteTimeout)
		defer cancel()
		receipt, readErr := s.store.GetSiteOutcomeReceipt(receiptCtx, e.ID)
		if readErr != nil || receipt == nil {
			return errors.Join(errSiteOutcomePending, err, readErr)
		}
		_, hash, _ := e.Payload()
		if receipt.Hash != hash {
			return model.ErrSiteOutcomeConflict
		}
	}
	return nil
}

func (s *siteOutcomeService) flushLocked(ctx context.Context) error {
	// Map iteration is not event order; append first, then replay the journal's
	// stable order for all known events, including a prior process's candidates.
	for id, event := range s.volatile {
		if err := s.journal.Append(ctx, event); err != nil {
			return errors.Join(errSiteOutcomeUnavailable, err)
		}
		delete(s.volatile, id)
	}
	for {
		events, err := s.journal.Pending(ctx, 100)
		if err != nil {
			return err
		}
		if len(events) == 0 {
			return s.journal.Check(ctx)
		}
		for _, event := range events {
			if err := s.apply(ctx, event); err != nil {
				return err
			}
			if err := s.journal.Ack(ctx, event); err != nil {
				return errors.Join(errSiteOutcomePending, err)
			}
		}
	}
}

// replayDecisionsLocked rebuilds durable reconciliation claims that lost their
// journal event. It reuses the handler's exact ID and payload shape so a late
// replay cannot invent a second outcome or contact the provider.
func (s *siteOutcomeService) replayDecisionsLocked(ctx context.Context) error {
	replays, err := s.store.ListUnreplayedSiteCheckinDecisions(ctx)
	if err != nil {
		return err
	}
	for _, replay := range replays {
		event := model.SiteOutcome{ID: sql.SiteCheckinRecoveryEventID(replay.AttemptID, replay.AttemptNo, replay.Source), Kind: "checkin", SiteID: replay.SiteID, SiteAccountID: replay.SiteAccountID,
			OccurredAt: replay.DecidedAt, LocalDay: replay.LocalDay, Decision: &model.SiteOutcomeDecision{Source: replay.Source},
			Checkin: &model.SiteOutcomeCheckin{AttemptID: replay.AttemptID, RunID: replay.RunID, AttemptNo: replay.AttemptNo, Status: provider.CheckinAlreadyChecked,
				Message: "已由用户人工确认该记录已签到", RewardText: replay.RewardText, BalanceBefore: replay.BalanceBefore, BalanceCurrency: replay.BalanceCurrency}}
		if replay.Source == "upstream_status" {
			event.Checkin.Message = "已核对上游签到状态"
		}
		if replay.TaskID != "" && replay.TaskStatus != "success" {
			task, taskErr := s.store.GetSiteTask(ctx, replay.TaskID)
			if taskErr != nil {
				return taskErr
			}
			if task.SiteID == replay.SiteID && task.SiteAccountID == replay.SiteAccountID {
				event.Task = outcomeTask(task, model.SiteTaskStatusSuccess, "checkin_run:"+strconv.FormatInt(replay.RunID, 10), "")
			}
		}
		payload, _, err := event.Payload()
		if err != nil {
			return err
		}
		var immutable model.SiteOutcome
		if err := json.Unmarshal(payload, &immutable); err != nil {
			return err
		}
		s.volatile[immutable.ID] = immutable
	}
	return nil
}

func (s *siteOutcomeService) flush(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flushLocked(ctx)
}

func (s *siteOutcomeService) hasVolatile() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.volatile) > 0
}

func (s *siteOutcomeService) hasPending(ctx context.Context) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.volatile) > 0 || s.journal == nil {
		return len(s.volatile) > 0
	}
	count, err := s.journal.Count(ctx)
	return err != nil || count > 0
}

func (s *siteOutcomeService) ready(ctx context.Context) error {
	if s == nil || s.journal == nil {
		return errSiteOutcomeUnavailable
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.startupPending || len(s.volatile) > 0 {
		return errSiteOutcomeUnavailable
	}
	if err := s.journal.Check(ctx); err != nil {
		return errors.Join(errSiteOutcomeUnavailable, err)
	}
	count, err := s.journal.Count(ctx)
	if err != nil {
		return errors.Join(errSiteOutcomeUnavailable, err)
	}
	if count > 0 {
		return errSiteOutcomePending
	}
	return nil
}

// bootstrap may be retried by the worker; unknown transitions run exactly once,
// after every durable known result has been applied and acknowledged.
func (s *siteOutcomeService) bootstrap(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.replayDecisionsLocked(ctx); err != nil {
		return err
	}
	if err := s.flushLocked(ctx); err != nil {
		return err
	}
	if s.startupPending {
		if err := s.store.RecoverSiteCheckins(ctx, time.Now().UnixMilli()); err != nil {
			return err
		}
		s.startupPending = false
	}
	return nil
}

func (s *siteOutcomeService) start(ctx context.Context, wg *sync.WaitGroup, onReady func()) {
	wg.Add(1)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				attempt, cancel := context.WithTimeout(ctx, siteOutcomeWriteTimeout)
				err := s.bootstrap(attempt)
				cancel()
				if err == nil && onReady != nil {
					onReady()
				}
			}
		}
	}()
}
