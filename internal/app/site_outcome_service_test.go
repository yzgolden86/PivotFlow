package app

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/site/outcome"
	"github.com/yzgolden86/PivotFlow/internal/storage"
)

type r07OutcomeFaultStore struct {
	storage.Store
	mu               sync.Mutex
	down, loseCommit bool
	closed           atomic.Bool
}

func (s *r07OutcomeFaultStore) Close() error {
	s.closed.Store(true)
	return nil
}

func (s *r07OutcomeFaultStore) ApplySiteOutcome(ctx context.Context, e model.SiteOutcome) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.down {
		return errors.New("synthetic primary unavailable")
	}
	if err := s.Store.ApplySiteOutcome(ctx, e); err != nil {
		return err
	}
	if s.loseCommit {
		s.loseCommit = false
		return errors.New("synthetic lost commit acknowledgement")
	}
	return nil
}
func (s *r07OutcomeFaultStore) GetSiteOutcomeReceipt(ctx context.Context, id string) (*model.SiteOutcomeReceipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.down {
		return nil, errors.New("synthetic primary unavailable")
	}
	return s.Store.GetSiteOutcomeReceipt(ctx, id)
}

type r07OutcomeFaultJournal struct {
	siteOutcomeJournal
	fail, loseAck bool
}

type r07ShutdownTrackingJournal struct {
	siteOutcomeJournal
	closed atomic.Bool
}

func (j *r07ShutdownTrackingJournal) Close() error {
	err := j.siteOutcomeJournal.Close()
	if err == nil {
		j.closed.Store(true)
	}
	return err
}

type r07PermanentCountFailureJournal struct {
	siteOutcomeJournal
}

func (j *r07PermanentCountFailureJournal) Count(context.Context) (int64, error) {
	return 0, errors.New("synthetic permanent journal count failure")
}

func (j *r07PermanentCountFailureJournal) Check(context.Context) error {
	return nil
}

func (j *r07OutcomeFaultJournal) Append(ctx context.Context, e model.SiteOutcome) error {
	if j.fail {
		return errors.New("synthetic disk unavailable")
	}
	return j.siteOutcomeJournal.Append(ctx, e)
}
func (j *r07OutcomeFaultJournal) Check(ctx context.Context) error {
	if j.fail {
		return errors.New("synthetic disk unavailable")
	}
	return j.siteOutcomeJournal.Check(ctx)
}
func (j *r07OutcomeFaultJournal) Ack(ctx context.Context, e model.SiteOutcome) error {
	if j.loseAck {
		j.loseAck = false
		return errors.New("synthetic journal ack failed")
	}
	return j.siteOutcomeJournal.Ack(ctx, e)
}

func r07ServiceOutcome(t *testing.T) (storage.Store, model.SiteOutcome, *outcome.Journal, string) {
	t.Helper()
	service, site, account := newSiteRefreshTestService(t, r07BalanceResultAdapter{})
	ctx := context.Background()
	task := newSiteTask("refresh", site.ID, account.ID, 1)
	if err := service.store.CreateSiteTask(ctx, task); err != nil {
		t.Fatal(err)
	}
	value := 77.25
	e := model.SiteOutcome{ID: "balance:" + task.ID, Kind: "balance", SiteID: site.ID, SiteAccountID: account.ID, OccurredAt: time.Now().UnixMilli(), LocalDay: "2026-12-09", Balance: &value, Currency: "CNY", Task: &model.SiteOutcomeTask{ID: task.ID, Status: "success", ProgressJSON: `{"completed":1,"total":1}`, ResultRef: "site_account:1"}}
	path := filepath.Join(t.TempDir(), "outcomes.db")
	j, err := outcome.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = j.Close() })
	return service.store, e, j, path
}

func TestR07KnownResultSurvivesJournalReopenAndOnlyReplaysSQL(t *testing.T) {
	store, e, j, path := r07ServiceOutcome(t)
	fault := &r07OutcomeFaultStore{Store: store, down: true}
	recovery := newSiteOutcomeService(fault, j)
	if err := recovery.record(e); err == nil {
		t.Fatal("unpersisted primary result reported success")
	}
	if err := recovery.ready(context.Background()); err == nil {
		t.Fatal("admitted new site work while known result pending")
	}
	if count, err := j.Count(context.Background()); err != nil || count != 1 {
		t.Fatalf("known result is not durable: %d %v", count, err)
	}
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := outcome.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	restarted := newSiteOutcomeService(store, reopened)
	if err := restarted.flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := restarted.ready(context.Background()); err != nil {
		t.Fatal(err)
	}
	task, err := store.GetSiteTask(context.Background(), e.Task.ID)
	if err != nil || task.Status != "success" {
		t.Fatalf("recovered result missing: %+v %v", task, err)
	}
	if count, err := reopened.Count(context.Background()); err != nil || count != 0 {
		t.Fatalf("result was not acknowledged: %d %v", count, err)
	}
}

func TestR07LostPrimaryCommitUsesMatchingReceiptBeforeAck(t *testing.T) {
	store, e, j, _ := r07ServiceOutcome(t)
	fault := &r07OutcomeFaultStore{Store: store, loseCommit: true}
	recovery := newSiteOutcomeService(fault, j)
	if err := recovery.record(e); err != nil {
		t.Fatalf("matching primary receipt not used after lost commit ack: %v", err)
	}
	if count, err := j.Count(context.Background()); err != nil || count != 0 {
		t.Fatalf("verified receipt not acknowledged: %d %v", count, err)
	}
	if err := recovery.flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	rows, err := store.ListSiteAccountBalanceSnapshots(context.Background(), "", "")
	if err != nil || len(rows) != 1 || rows[0].Balance != 77.25 {
		t.Fatalf("duplicate/lost business result: %+v %v", rows, err)
	}
}

func TestR07JournalAppendFailureRetainsKnownCandidateAndBlocksAdmission(t *testing.T) {
	store, e, j, _ := r07ServiceOutcome(t)
	faultJ := &r07OutcomeFaultJournal{siteOutcomeJournal: j, fail: true}
	faultStore := &r07OutcomeFaultStore{Store: store, down: true}
	recovery := newSiteOutcomeService(faultStore, faultJ)
	if err := recovery.record(e); err == nil {
		t.Fatal("non-durable event reported success")
	}
	*e.Balance = 0
	if err := recovery.ready(context.Background()); err == nil {
		t.Fatal("journal failure admitted new site work")
	}
	faultJ.fail = false
	faultStore.down = false
	if err := recovery.flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	account, err := store.GetSiteAccount(context.Background(), e.SiteAccountID)
	if err != nil || account.Balance == nil || *account.Balance != 77.25 {
		t.Fatalf("volatile immutable candidate was lost: %+v %v", account, err)
	}
	if err := recovery.ready(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestR07JournalAckFailureReplaysOneKnownResult(t *testing.T) {
	store, e, j, _ := r07ServiceOutcome(t)
	faultJ := &r07OutcomeFaultJournal{siteOutcomeJournal: j, loseAck: true}
	recovery := newSiteOutcomeService(store, faultJ)
	if err := recovery.record(e); err == nil {
		t.Fatal("ack failure must remain pending")
	}
	if err := recovery.flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	rows, err := store.ListSiteAccountBalanceSnapshots(context.Background(), "", "")
	if err != nil || len(rows) != 1 {
		t.Fatalf("ack replay changed outcomes: %+v %v", rows, err)
	}
}

func TestR07ShutdownUsesIndependentFlushContextAfterCallerCancellation(t *testing.T) {
	store, e, j, _ := r07ServiceOutcome(t)
	faultStore := &r07OutcomeFaultStore{Store: store}
	faultJournal := &r07OutcomeFaultJournal{siteOutcomeJournal: j, fail: true}
	recovery := newSiteOutcomeService(faultStore, faultJournal)
	if err := recovery.record(e); err == nil {
		t.Fatal("synthetic journal failure unexpectedly persisted the known result")
	}
	faultJournal.fail = false
	baseCtx, baseCancel := context.WithCancel(context.Background())
	baseCancel()
	srv := &Server{
		store: faultStore,
		siteControl: &siteControlService{
			outcomes:       recovery,
			tasks:          make(map[string]context.CancelFunc),
			taskStopCauses: make(map[string]context.CancelCauseFunc),
		},
		baseCtx:      baseCtx,
		baseCancel:   baseCancel,
		shutdownCh:   make(chan struct{}),
		shutdownDone: make(chan struct{}),
	}
	callerCtx, callerCancel := context.WithCancel(context.Background())
	callerCancel()
	_ = srv.Shutdown(callerCtx)
	task, err := store.GetSiteTask(context.Background(), e.Task.ID)
	if err != nil || task.Status != model.SiteTaskStatusSuccess {
		t.Fatalf("shutdown lost the known result: %+v %v", task, err)
	}
}

func TestR07ShutdownDoesNotCloseResourceOwnedByRunningWorker(t *testing.T) {
	store, _, j, _ := r07ServiceOutcome(t)
	tracked := &r07ShutdownTrackingJournal{siteOutcomeJournal: j}
	recovery := newSiteOutcomeService(store, tracked)
	baseCtx, baseCancel := context.WithCancel(context.Background())
	srv := &Server{
		store: store,
		siteControl: &siteControlService{
			outcomes:       recovery,
			tasks:          make(map[string]context.CancelFunc),
			taskStopCauses: make(map[string]context.CancelCauseFunc),
		},
		baseCtx:      baseCtx,
		baseCancel:   baseCancel,
		shutdownCh:   make(chan struct{}),
		shutdownDone: make(chan struct{}),
	}
	release := make(chan struct{})
	workerDone := make(chan struct{})
	srv.wg.Add(1)
	go func() {
		defer srv.wg.Done()
		defer close(workerDone)
		<-release
		_ = tracked.Check(context.Background())
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if err := srv.Shutdown(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("shutdown error=%v, want deadline", err)
	}
	if tracked.closed.Load() {
		t.Fatal("shutdown closed the journal while its worker still owned it")
	}
	close(release)
	select {
	case <-workerDone:
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not stop after release")
	}
	if err := tracked.Check(context.Background()); err != nil {
		t.Fatalf("journal became unusable after timeout: %v", err)
	}
}

func TestR07ShutdownContinuesAfterCallerDeadline(t *testing.T) {
	store, _, j, _ := r07ServiceOutcome(t)
	tracked := &r07ShutdownTrackingJournal{siteOutcomeJournal: j}
	recovery := newSiteOutcomeService(store, tracked)
	baseCtx, baseCancel := context.WithCancel(context.Background())
	srv := &Server{
		store: store,
		siteControl: &siteControlService{
			outcomes:       recovery,
			tasks:          make(map[string]context.CancelFunc),
			taskStopCauses: make(map[string]context.CancelCauseFunc),
		},
		baseCtx:      baseCtx,
		baseCancel:   baseCancel,
		shutdownCh:   make(chan struct{}),
		shutdownDone: make(chan struct{}),
	}
	release := make(chan struct{})
	srv.wg.Add(1)
	go func() {
		defer srv.wg.Done()
		<-release
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	if err := srv.Shutdown(ctx); !errors.Is(err, context.DeadlineExceeded) {
		cancel()
		t.Fatalf("shutdown error=%v, want deadline", err)
	}
	cancel()
	close(release)

	deadline := time.Now().Add(2 * time.Second)
	for !tracked.closed.Load() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !tracked.closed.Load() {
		t.Fatal("shutdown stopped permanently after the caller deadline")
	}
	secondCtx, secondCancel := context.WithTimeout(context.Background(), time.Second)
	defer secondCancel()
	if err := srv.Shutdown(secondCtx); err != nil {
		t.Fatalf("completed shutdown was not observable on a later call: %v", err)
	}
}

func TestR07ShutdownStopsRetryingWhenJournalCountIsPermanentlyUnavailable(t *testing.T) {
	store, _, j, _ := r07ServiceOutcome(t)
	tracked := &r07ShutdownTrackingJournal{siteOutcomeJournal: &r07PermanentCountFailureJournal{siteOutcomeJournal: j}}
	recovery := newSiteOutcomeService(store, tracked)
	baseCtx, baseCancel := context.WithCancel(context.Background())
	srv := &Server{
		store: store,
		siteControl: &siteControlService{
			outcomes:       recovery,
			tasks:          make(map[string]context.CancelFunc),
			taskStopCauses: make(map[string]context.CancelCauseFunc),
		},
		baseCtx:               baseCtx,
		baseCancel:            baseCancel,
		client:                &http.Client{},
		shutdownCh:            make(chan struct{}),
		shutdownDone:          make(chan struct{}),
		shutdownRetryInterval: time.Millisecond,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err == nil {
		t.Fatal("permanent journal failure was reported as graceful shutdown")
	}
	if !tracked.closed.Load() {
		t.Fatal("shutdown never released its journal after permanent failure")
	}
}

func TestR07ShutdownRetriesVolatileOutcomeBeforeClosingResources(t *testing.T) {
	store, known, j, journalPath := r07ServiceOutcome(t)
	faultStore := &r07OutcomeFaultStore{Store: store, down: true}
	tracked := &r07ShutdownTrackingJournal{siteOutcomeJournal: j}
	recovery := newSiteOutcomeService(faultStore, tracked)
	if err := recovery.record(known); err == nil {
		t.Fatal("synthetic failure unexpectedly persisted the known result")
	}
	if count, err := j.Count(context.Background()); err != nil || count != 1 {
		t.Fatalf("known candidate was not durable before shutdown: %d %v", count, err)
	}
	if err := recovery.ready(context.Background()); err == nil {
		t.Fatal("shutdown admitted site work while a known result was pending")
	}
	baseCtx, baseCancel := context.WithCancel(context.Background())
	srv := &Server{
		store: faultStore,
		siteControl: &siteControlService{
			outcomes:       recovery,
			tasks:          make(map[string]context.CancelFunc),
			taskStopCauses: make(map[string]context.CancelCauseFunc),
		},
		baseCtx:               baseCtx,
		baseCancel:            baseCancel,
		client:                &http.Client{},
		shutdownCh:            make(chan struct{}),
		shutdownDone:          make(chan struct{}),
		shutdownRetryInterval: 10 * time.Millisecond,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	_ = srv.Shutdown(ctx)
	cancel()
	if tracked.closed.Load() || faultStore.closed.Load() {
		t.Fatal("shutdown closed resources while a known result was not durable")
	}
	faultStore.mu.Lock()
	faultStore.down = false
	faultStore.mu.Unlock()
	select {
	case <-srv.shutdownDone:
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown finalizer did not complete after primary recovery")
	}
	if !tracked.closed.Load() || !faultStore.closed.Load() {
		t.Fatal("shutdown retry did not persist and close recovered resources")
	}
	account, err := store.GetSiteAccount(context.Background(), known.SiteAccountID)
	if err != nil || account.Balance == nil || *account.Balance != *known.Balance {
		t.Fatalf("recovered shutdown did not persist the business result: %+v %v", account, err)
	}
	receipt, err := store.GetSiteOutcomeReceipt(context.Background(), known.ID)
	if err != nil || receipt == nil || receipt.ID != known.ID {
		t.Fatalf("recovered shutdown did not persist the receipt: %+v %v", receipt, err)
	}
	reopened, err := outcome.Open(journalPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	if pending, err := reopened.Count(context.Background()); err != nil || pending != 0 {
		t.Fatalf("recovered shutdown did not acknowledge its durable journal: %d %v", pending, err)
	}
	secondCtx, secondCancel := context.WithTimeout(context.Background(), time.Second)
	defer secondCancel()
	// The finalizer records its first result even if that result was observed by
	// an earlier deadline. All later callers reuse that immutable outcome.
	_ = srv.Shutdown(secondCtx)
}

type r07BlockingCloseJournal struct {
	siteOutcomeJournal
	started chan struct{}
	release chan struct{}
}

func (j *r07BlockingCloseJournal) Close() error {
	close(j.started)
	<-j.release
	return j.siteOutcomeJournal.Close()
}

func TestR07ShutdownCompletionWaitsForJournalClose(t *testing.T) {
	store, known, journal, _ := r07ServiceOutcome(t)
	faultStore := &r07OutcomeFaultStore{Store: store}
	blockedJournal := &r07BlockingCloseJournal{
		siteOutcomeJournal: journal, started: make(chan struct{}), release: make(chan struct{}),
	}
	var releaseOnce sync.Once
	releaseJournal := func() { releaseOnce.Do(func() { close(blockedJournal.release) }) }
	t.Cleanup(releaseJournal)
	recovery := newSiteOutcomeService(faultStore, blockedJournal)
	if err := recovery.record(known); err != nil {
		t.Fatal(err)
	}
	baseCtx, baseCancel := context.WithCancel(context.Background())
	srv := &Server{
		store: faultStore,
		siteControl: &siteControlService{
			outcomes: recovery, tasks: make(map[string]context.CancelFunc), taskStopCauses: make(map[string]context.CancelCauseFunc),
		},
		baseCtx: baseCtx, baseCancel: baseCancel, client: &http.Client{},
		shutdownCh: make(chan struct{}), shutdownDone: make(chan struct{}),
	}
	result := make(chan error, 1)
	go func() { result <- srv.Shutdown(context.Background()) }()
	select {
	case <-blockedJournal.started:
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown never reached journal close")
	}
	if faultStore.closed.Load() {
		t.Fatal("primary store closed before journal close completed")
	}
	select {
	case <-srv.shutdownDone:
		t.Fatal("finalizer reported completion while journal close was blocked")
	default:
	}
	select {
	case err := <-result:
		t.Fatalf("shutdown returned before the journal closed: %v", err)
	default:
	}
	releaseJournal()
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown did not finish after journal close resumed")
	}
	if !faultStore.closed.Load() {
		t.Fatal("shutdown completed without closing the primary store")
	}
	receipt, err := store.GetSiteOutcomeReceipt(context.Background(), known.ID)
	if err != nil || receipt == nil || receipt.ID != known.ID {
		t.Fatalf("shutdown lost the durable outcome receipt: %+v %v", receipt, err)
	}
}

func configureSiteOutcomeJournalForTest(t *testing.T, service *siteControlService) {
	t.Helper()
	j, err := outcome.Open(filepath.Join(t.TempDir(), "site-outcomes.db"))
	if err != nil {
		t.Fatal(err)
	}
	service.outcomes = newSiteOutcomeService(service.store, j)
	t.Cleanup(func() { _ = j.Close() })
}

type r07RecoveryOrderStore struct {
	storage.Store
	eventID               string
	sawKnownBeforeUnknown bool
}

func (s *r07RecoveryOrderStore) RecoverSiteCheckins(ctx context.Context, now int64) error {
	receipt, err := s.GetSiteOutcomeReceipt(ctx, s.eventID)
	if err != nil || receipt == nil {
		return errors.New("known result was not replayed before recovery")
	}
	s.sawKnownBeforeUnknown = true
	return s.Store.RecoverSiteCheckins(ctx, now)
}

func TestR07ServerReplaysKnownBeforeUnknownRecoveryAndSchedulerAdmission(t *testing.T) {
	store, e, j, path := r07ServiceOutcome(t)
	if err := j.Append(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	ordered := &r07RecoveryOrderStore{Store: store, eventID: e.ID}
	server := NewServer(ordered)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := server.Shutdown(ctx); err != nil {
			t.Error(err)
		}
	}()
	if err := server.EnableDurableSiteOutcomes(path); err != nil {
		t.Fatal(err)
	}
	if !ordered.sawKnownBeforeUnknown {
		t.Fatal("startup skipped known-outcome recovery")
	}
	if err := server.siteControl.outcomeAdmission(context.Background()); err != nil {
		t.Fatalf("recovered server blocked: %v", err)
	}
	task, err := store.GetSiteTask(context.Background(), e.Task.ID)
	if err != nil || task.Status != "success" {
		t.Fatalf("known task not recovered before use: %+v %v", task, err)
	}
}

func TestR07ServerJournalFailureBlocksSiteWorkAndKeepsControlPlaneReadable(t *testing.T) {
	service, site, account := newSiteRefreshTestService(t, &checkinMethodTestAdapter{})
	server := NewServer(service.store)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := server.Shutdown(ctx); err != nil {
			t.Error(err)
		}
	}()
	blocked := filepath.Join(t.TempDir(), "directory")
	if err := os.Mkdir(blocked, 0700); err != nil {
		t.Fatal(err)
	}
	if err := server.EnableDurableSiteOutcomes(blocked); err == nil {
		t.Fatal("directory journal accepted")
	}
	if err := server.siteControl.outcomeAdmission(context.Background()); err == nil {
		t.Fatal("journal failure admitted side effects")
	}
	got, err := server.store.GetSite(context.Background(), site.ID)
	if err != nil || got.ID != site.ID {
		t.Fatalf("unrelated read blocked by site journal failure: %+v %v", got, err)
	}
	if _, _, err := server.siteControl.submitAccountTask(context.Background(), account, "checkin", false, false); err == nil {
		t.Fatal("journal failure accepted a check-in task")
	}
}
