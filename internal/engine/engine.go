// SPDX-License-Identifier: MIT
// Package engine orchestrates the core operations: scan, status, and sync.
// It coordinates between discovery, gitx, config, and registry packages.
package engine

import (
	"context"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/skaphos/repokeeper/v2/internal/config"
	"github.com/skaphos/repokeeper/v2/internal/discovery"
	"github.com/skaphos/repokeeper/v2/internal/model"
	"github.com/skaphos/repokeeper/v2/internal/obs"
	"github.com/skaphos/repokeeper/v2/internal/pathutil"
	"github.com/skaphos/repokeeper/v2/internal/registry"
	"github.com/skaphos/repokeeper/v2/internal/repometa"
	"github.com/skaphos/repokeeper/v2/internal/sortutil"
	"github.com/skaphos/repokeeper/v2/internal/vcs"
)

// FilterKind represents the --only filter options.
type FilterKind string

const (
	FilterAll            FilterKind = "all"
	FilterErrors         FilterKind = "errors"
	FilterDirty          FilterKind = "dirty"
	FilterClean          FilterKind = "clean"
	FilterGone           FilterKind = "gone"
	FilterDiverged       FilterKind = "diverged"
	FilterBehind         FilterKind = "behind"
	FilterAhead          FilterKind = "ahead"
	FilterEqual          FilterKind = "equal"
	FilterRemoteMismatch FilterKind = "remote-mismatch"
	FilterMissing        FilterKind = "missing"
)

// knownFilterKinds is the set of filter values the engine understands. It backs
// both up-front validation (ParseFilterKind) and the internal fail-closed
// defense so an unrecognized filter never silently matches every repository.
var knownFilterKinds = map[FilterKind]struct{}{
	FilterAll:            {},
	FilterErrors:         {},
	FilterDirty:          {},
	FilterClean:          {},
	FilterGone:           {},
	FilterDiverged:       {},
	FilterBehind:         {},
	FilterAhead:          {},
	FilterEqual:          {},
	FilterRemoteMismatch: {},
	FilterMissing:        {},
}

// isKnownFilterKind reports whether kind is a recognized filter value. An empty
// kind is the conventional "no filter" and is treated as FilterAll (match all),
// so only genuinely unrecognized values are rejected.
func isKnownFilterKind(kind FilterKind) bool {
	if kind == "" {
		return true
	}
	_, ok := knownFilterKinds[kind]
	return ok
}

// ParseFilterKind validates a raw --only/filter value and returns the typed
// FilterKind. An empty value defaults to FilterAll; any other unrecognized value
// fails closed with an error rather than matching every repository. Callers may
// validate up front with this helper; the engine also fails closed internally
// for defense in depth, so adopting it is not required.
func ParseFilterKind(raw string) (FilterKind, error) {
	kind := FilterKind(strings.ToLower(strings.TrimSpace(raw)))
	if kind == "" {
		return FilterAll, nil
	}
	if !isKnownFilterKind(kind) {
		return "", fmt.Errorf("unknown filter %q", raw)
	}
	return kind, nil
}

const workerChannelBufferMin = 1

// Engine is the core orchestrator for RepoKeeper operations.
type Engine struct {
	cfg        *config.Config
	registry   *registry.Registry
	adapter    vcs.Adapter
	classifier vcs.ErrorClassifier
	normalizer vcs.URLNormalizer
	logger     obs.Logger

	registryMu sync.Mutex
}

// New creates a new Engine with the given configuration.
func New(cfg *config.Config, reg *registry.Registry, adapter vcs.Adapter, classifier vcs.ErrorClassifier, normalizer vcs.URLNormalizer, logger obs.Logger) *Engine {
	if adapter == nil {
		adapter = vcs.NewGitAdapter(nil)
	}
	if classifier == nil {
		classifier = vcs.NewGitErrorClassifier()
	}
	if normalizer == nil {
		normalizer = vcs.NewGitURLNormalizer()
	}
	if logger == nil {
		logger = obs.NopLogger()
	}
	return &Engine{
		cfg:        cfg,
		registry:   reg,
		adapter:    adapter,
		classifier: classifier,
		normalizer: normalizer,
		logger:     logger,
	}
}

// Config returns the engine configuration reference.
func (e *Engine) Config() *config.Config { return e.cfg }

// Registry returns the engine registry reference.
func (e *Engine) Registry() *registry.Registry { return e.registry }

// ReloadConfig refreshes the engine configuration and registry from disk.
func (e *Engine) ReloadConfig(path string) error {
	cfg, err := config.Load(path)
	if err != nil {
		return err
	}
	if cfg.Registry == nil {
		return fmt.Errorf("registry not found in %q", path)
	}
	e.registryMu.Lock()
	e.cfg = cfg
	e.registry = cfg.Registry
	e.registryMu.Unlock()
	return nil
}

// Adapter returns the engine VCS adapter.
func (e *Engine) Adapter() vcs.Adapter { return e.adapter }

// ScanOptions configures a scan operation.
type ScanOptions struct {
	Roots          []string
	Exclude        []string
	FollowSymlinks bool
}

// Scan discovers repos and updates the registry.
func (e *Engine) Scan(ctx context.Context, opts ScanOptions) ([]model.RepoStatus, error) {
	if e.registry == nil {
		e.registry = &registry.Registry{}
	}

	roots := opts.Roots
	if len(roots) == 0 {
		return nil, errors.New("no scan roots provided")
	}
	exclude := opts.Exclude
	if len(exclude) == 0 {
		exclude = e.cfg.Exclude
	}

	if err := e.registry.ValidatePaths(); err != nil {
		return nil, err
	}
	ignoredPaths := ignoredPathSet(e.cfg)
	if len(ignoredPaths) > 0 {
		e.registry.Entries = filterRegistryEntriesByIgnoredPaths(e.registry.Entries, ignoredPaths)
	}

	results, err := discovery.Scan(ctx, discovery.Options{
		Roots:          roots,
		Exclude:        exclude,
		FollowSymlinks: opts.FollowSymlinks,
		Adapter:        e.adapter,
	})
	if err != nil {
		return nil, err
	}

	now := time.Now()
	discoveredPaths := make(map[string]struct{}, len(results))
	var statuses []model.RepoStatus
	for _, res := range results {
		discoveredPath := filepath.Clean(res.Path)
		if ignoredPaths[discoveredPath] {
			// User-marked ignored paths are never re-added by scan.
			continue
		}
		discoveredPaths[discoveredPath] = struct{}{}
		repoID := res.RepoID
		if repoID == "" {
			repoID = "local:" + filepath.ToSlash(res.Path)
		}
		seedEntry := registry.Entry{}
		if existing := e.registry.FindEntry(repoID, res.Path); existing != nil {
			seedEntry = *existing
		}

		status := model.RepoStatus{
			RepoID:        repoID,
			Path:          res.Path,
			Bare:          res.Bare,
			Remotes:       res.Remotes,
			PrimaryRemote: res.PrimaryRemote,
		}
		registry.SeedRepoMetadataStatus(seedEntry, &status)
		metadataObserved := repometa.Apply(&status)

		entry := registry.Entry{
			RepoID:    repoID,
			Path:      res.Path,
			RemoteURL: res.RemoteURL,
			LastSeen:  now,
			Status:    registry.StatusPresent,
		}
		e.upsertScannedEntry(entry, status, metadataObserved)
		checkoutID := ""
		if entry := e.registry.FindEntry(repoID, res.Path); entry != nil {
			checkoutID = entry.CheckoutID
		}

		status.CheckoutID = checkoutID
		statuses = append(statuses, status)
	}
	for i := range e.registry.Entries {
		entryPath := filepath.Clean(e.registry.Entries[i].Path)
		if _, ok := discoveredPaths[entryPath]; ok {
			continue
		}
		if !pathUnderAnyRoot(entryPath, roots) {
			continue
		}
		// Any registry entry under scanned roots that was not rediscovered is
		// treated as absent/missing after this scan.
		e.registry.Entries[i].Status = registry.StatusMissing
	}
	sortRepoStatuses(statuses)
	e.setRegistryUpdatedAt(now)

	return statuses, nil
}

func pathUnderAnyRoot(path string, roots []string) bool {
	for _, root := range roots {
		rel, err := filepath.Rel(filepath.Clean(root), path)
		if err != nil {
			continue
		}
		if rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))) {
			return true
		}
	}
	return false
}

func ignoredPathSet(cfg *config.Config) map[string]bool {
	if cfg == nil {
		return make(map[string]bool)
	}
	// Convert pathutil.IgnoredPathSet result (map[string]struct{}) to map[string]bool
	pathSet := pathutil.IgnoredPathSet(cfg.IgnoredPaths, pathutil.CleanNormalize)
	out := make(map[string]bool, len(pathSet))
	for k := range pathSet {
		out[k] = true
	}
	return out
}

func filterRegistryEntriesByIgnoredPaths(entries []registry.Entry, ignored map[string]bool) []registry.Entry {
	if len(entries) == 0 || len(ignored) == 0 {
		return entries
	}
	kept := make([]registry.Entry, 0, len(entries))
	for _, entry := range entries {
		if ignored[filepath.Clean(entry.Path)] {
			continue
		}
		kept = append(kept, entry)
	}
	return kept
}

// StatusOptions configures a status operation.
type StatusOptions struct {
	Filter      FilterKind
	Concurrency int
	Timeout     int // seconds per repo
}

// Status inspects all registered repos and returns their status.
func (e *Engine) Status(ctx context.Context, opts StatusOptions) (*model.StatusReport, error) {
	if e.registry == nil {
		return nil, errors.New("registry not loaded")
	}

	concurrency := opts.Concurrency
	if concurrency <= 0 {
		concurrency = e.cfg.Defaults.Concurrency
		if concurrency <= 0 {
			concurrency = 4
		}
	}
	timeoutSeconds := opts.Timeout
	if timeoutSeconds <= 0 {
		timeoutSeconds = e.cfg.Defaults.TimeoutSeconds
	}

	entries := e.loadStatusEntries()
	allResults, results := e.collectStatusResults(ctx, entries, concurrency, timeoutSeconds, opts.Filter)
	e.writeRepoMetadataSnapshots(allResults)
	return e.buildStatusReport(results), nil
}

// loadStatusEntries snapshots the registry entries to decouple worker scheduling
// from concurrent registry updates.
func (e *Engine) loadStatusEntries() []registry.Entry {
	return append([]registry.Entry(nil), e.registry.Entries...)
}

// collectStatusResults runs all repo inspections concurrently using the semaphore+channel
// pattern, drains results, and applies the filter. The concurrency model is preserved
// exactly: semaphore controls parallelism, out channel buffers worker output.
func (e *Engine) collectStatusResults(ctx context.Context, entries []registry.Entry, concurrency, timeoutSeconds int, filter FilterKind) ([]model.RepoStatus, []model.RepoStatus) {
	type result struct {
		status model.RepoStatus
	}

	allResults := make([]model.RepoStatus, 0, len(entries))
	results := make([]model.RepoStatus, 0, len(entries))
	sem := make(chan struct{}, concurrency)
	out := make(chan result, workerChannelBufferSize(len(entries), concurrency))
	spawned := 0

	for _, entry := range entries {
		sem <- struct{}{}
		spawned++
		go func(entry registry.Entry) {
			status := e.statusWorker(ctx, entry, timeoutSeconds)
			<-sem // release before writing to out to prevent deadlock when out is full
			out <- result{status: status}
		}(entry)
	}

	for i := 0; i < spawned; i++ {
		res := <-out
		allResults = append(allResults, res.status)
		if filterStatus(filter, res.status, e.registry) {
			results = append(results, res.status)
		}
	}
	return allResults, results
}

func (e *Engine) statusWorker(ctx context.Context, entry registry.Entry, timeoutSeconds int) model.RepoStatus {
	if entry.Status == registry.StatusMissing {
		missing := model.RepoStatus{
			RepoID:     entry.RepoID,
			CheckoutID: entry.CheckoutID,
			Path:       entry.Path,
			Type:       entry.Type,
			Tracking:   model.Tracking{Status: model.TrackingNone},
			Error:      "path missing",
			ErrorClass: "missing",
		}
		registry.SeedRepoMetadataStatus(entry, &missing)
		return missing
	}
	repoCtx := ctx
	if timeoutSeconds > 0 {
		var cancel context.CancelFunc
		repoCtx, cancel = context.WithTimeout(ctx, time.Duration(timeoutSeconds)*time.Second)
		defer cancel()
	}
	status, err := e.InspectRepo(repoCtx, entry.Path)
	if err != nil {
		// Preserve partial results: represent per-repo inspect failures in-band
		// instead of aborting the full status run.
		partial := model.RepoStatus{
			RepoID:     entry.RepoID,
			CheckoutID: entry.CheckoutID,
			Path:       entry.Path,
			Type:       entry.Type,
			Tracking:   model.Tracking{Status: model.TrackingNone},
			Error:      err.Error(),
			ErrorClass: e.classifier.ClassifyError(err),
		}
		registry.SeedRepoMetadataStatus(entry, &partial)
		repometa.Apply(&partial)
		return partial
	}
	if status.RepoID == "" {
		status.RepoID = entry.RepoID
	}
	if status.CheckoutID == "" {
		status.CheckoutID = entry.CheckoutID
	}
	if entry.Type != "" {
		status.Type = entry.Type
	}
	return *status
}

func (e *Engine) writeRepoMetadataSnapshots(statuses []model.RepoStatus) {
	if len(statuses) == 0 {
		return
	}
	e.registryMu.Lock()
	defer e.registryMu.Unlock()
	if e.registry == nil {
		return
	}
	for _, status := range statuses {
		idx := e.registry.FindEntryIndex(status.RepoID, status.Path)
		if idx < 0 {
			continue
		}
		entry := e.registry.Entries[idx]
		registry.StoreRepoMetadataStatus(&entry, status)
		e.registry.Entries[idx] = entry
	}
}

func (e *Engine) buildStatusReport(results []model.RepoStatus) *model.StatusReport {
	sortRepoStatuses(results)
	return &model.StatusReport{
		GeneratedAt: time.Now(),
		Repos:       results,
	}
}

// SyncOptions configures a sync operation.
type SyncOptions struct {
	Filter               FilterKind
	Concurrency          int
	Timeout              int // seconds per repo
	ContinueOnError      bool
	DryRun               bool
	UpdateLocal          bool
	PushLocal            bool
	RebaseDirty          bool
	Force                bool
	ProtectedBranches    []string
	AllowProtectedRebase bool
	CheckoutMissing      bool
}

// SyncResult records the outcome for a single repo sync.
type SyncResult struct {
	// RepoID is the stable repository identity from the registry/status model.
	RepoID string
	// Path is the repository filesystem path the action applies to.
	Path string
	// Outcome is the typed sync outcome category.
	Outcome OutcomeKind
	// OK indicates whether the sync action succeeded.
	OK bool
	// Error contains the raw error text when OK is false or an action is skipped.
	Error string
	// ErrorClass is a coarse error class suitable for summary/exit handling.
	ErrorClass string
	// Action is a shell-like description of the executed or planned action.
	Action string
	// Planned indicates this item is a dry-run plan entry to be applied later.
	Planned bool
	// SkipReason carries typed skip rationale for outcomes that intentionally skip work.
	SkipReason string
	// RemoteTrackingRefs describes refs that the planned fetch would prune.
	RemoteTrackingRefs model.RemoteTrackingRefStatus
	// steps is the ordered list of typed VCS operations an executor performs for
	// this planned item. Execution dispatches on these steps rather than parsing
	// the human-readable Action string, so non-git backends and skip-with-fetch
	// plans route through the adapter correctly. It is intentionally unexported:
	// callers pass a plan straight from Sync into ExecuteSyncPlanWithCallbacks,
	// and struct copies preserve the field across package boundaries.
	steps []syncStep
	// localUpdate is set on --update-local plans for backends that support local
	// updates. The plan's steps were chosen from pre-fetch state, so the executor
	// uses this policy to re-derive them after the fetch has run.
	localUpdate *localUpdatePolicy
}

// localUpdatePolicy holds the --update-local options that decide what a sync
// does to a repository's local branch once it has been fetched.
type localUpdatePolicy struct {
	fetchAction string
	pushLocal   bool
	pull        PullRebasePolicyOptions
}

// localUpdateDecision is the local-update work chosen for one repository.
type localUpdateDecision struct {
	// steps is the full ordered step list, always starting with the fetch.
	steps  []syncStep
	action string
	// skipReason is non-empty when the local update is skipped; steps is then
	// fetch-only.
	skipReason string
	push       bool
}

// decide chooses the local-update work for status. The planner, the plan
// executor (after its fetch) and the direct apply path all decide through here
// so their safety checks cannot drift apart.
func (p localUpdatePolicy) decide(status *model.RepoStatus) localUpdateDecision {
	if p.pushLocal && status != nil && status.Tracking.Status == model.TrackingAhead {
		return localUpdateDecision{
			steps:  []syncStep{syncStepFetch, syncStepPush},
			action: p.fetchAction + " && git push",
			push:   true,
		}
	}
	if reason := pullRebaseSkipReason(status, p.pull); reason != "" {
		return localUpdateDecision{
			steps:      []syncStep{syncStepFetch},
			action:     p.fetchAction,
			skipReason: reason,
		}
	}
	// Local update proceeds: fetch, then pull --rebase, auto-stashing a dirty
	// worktree when --rebase-dirty is set so the rebase does not fail. The stash
	// steps are explicit because git pull --rebase has no built-in autostash here.
	steps := []syncStep{syncStepFetch}
	action := p.fetchAction
	stash := p.pull.RebaseDirty && status.Worktree != nil && status.Worktree.Dirty
	if stash {
		steps = append(steps, syncStepStashPush)
		action += " && git stash push -u -m \"" + preRebaseStashMessage + "\""
	}
	steps = append(steps, syncStepPullRebase)
	action += " && git pull --rebase --no-recurse-submodules"
	if stash {
		steps = append(steps, syncStepStashPop)
		action += " && git stash pop"
	}
	return localUpdateDecision{steps: steps, action: action}
}

// syncStep identifies a single VCS operation within an executable sync plan.
type syncStep string

const (
	syncStepClone      syncStep = "clone"
	syncStepFetch      syncStep = "fetch"
	syncStepStashPush  syncStep = "stash_push"
	syncStepPullRebase syncStep = "pull_rebase"
	syncStepStashPop   syncStep = "stash_pop"
	syncStepPush       syncStep = "push"
)

// preRebaseStashMessage is the stash message used when auto-stashing a dirty
// worktree before a pull --rebase during local update.
const preRebaseStashMessage = "repokeeper: pre-rebase stash"

// SyncResultCallback is invoked for each sync result as it is produced.
// Callbacks run on the coordinator goroutine, so callers can safely write
// terminal output without additional synchronization.
type SyncResultCallback func(SyncResult)

// SyncStartCallback is invoked when a planned repo action begins execution.
type SyncStartCallback func(SyncResult)

// OutcomeKind is the typed outcome category for a single sync result.
type OutcomeKind string

const (
	SyncOutcomeFailedInvalid         OutcomeKind = "failed_invalid"
	SyncOutcomeFailedCheckoutMissing OutcomeKind = "failed_checkout_missing"
	SyncOutcomeCheckoutMissing       OutcomeKind = "checkout_missing"
	SyncOutcomeFailedFetch           OutcomeKind = "failed_fetch"
	SyncOutcomeFetched               OutcomeKind = "fetched"
	SyncOutcomeFailedStash           OutcomeKind = "failed_stash"
	SyncOutcomeFailedRebase          OutcomeKind = "failed_rebase"
	SyncOutcomeFailedStashPop        OutcomeKind = "failed_stash_pop"
	SyncOutcomeFailedPush            OutcomeKind = "failed_push"
	SyncOutcomePushed                OutcomeKind = "pushed"
	SyncOutcomeSkippedNoUpstream     OutcomeKind = "skipped_no_upstream"
	SyncOutcomeSkippedMissing        OutcomeKind = "skipped_missing"
	SyncOutcomePlannedCheckout       OutcomeKind = "planned_checkout_missing"
	SyncOutcomePlannedPush           OutcomeKind = "planned_push"
	SyncOutcomeSkippedLocalUpdate    OutcomeKind = "skipped_local_update"
	SyncOutcomePlannedFetch          OutcomeKind = "planned_fetch"
	SyncOutcomeSkipped               OutcomeKind = "skipped"
	SyncOutcomeRebased               OutcomeKind = "rebased"
	SyncOutcomeStashedRebased        OutcomeKind = "stashed_rebased"
	SyncOutcomeFailedInspect         OutcomeKind = "failed_inspect"

	// Deprecated: use SyncResult.Planned instead of Error == SyncErrorDryRun.
	SyncErrorDryRun                   = "dry-run"
	SyncErrorMissing                  = "missing"
	SyncErrorSkipped                  = "skipped"
	SyncErrorSkippedNoUpstream        = "skipped-no-upstream"
	SyncErrorMissingRemoteForCheckout = "missing remote_url for checkout"
	SyncErrorSkippedLocalUpdatePrefix = "skipped-local-update: "
	SyncErrorFetchFailed              = "sync-fetch-failed"
	SyncErrorFetchAuth                = "sync-fetch-auth"
	SyncErrorFetchNetwork             = "sync-fetch-network"
	SyncErrorFetchTimeout             = "sync-fetch-timeout"
	SyncErrorFetchCorrupt             = "sync-fetch-corrupt"
	SyncErrorFetchMissingRemote       = "sync-fetch-missing-remote"

	// Skip reasons for pull/rebase policy checks
	SyncReasonUnknownStatus               = "unknown status"
	SyncReasonBareRepository              = "bare repository"
	SyncReasonDetachedHead                = "detached HEAD"
	SyncReasonDirtyStateUnknown           = "dirty state unknown"
	SyncReasonDirtyWorkingTree            = "dirty working tree"
	SyncReasonUpstreamNoLongerExists      = "upstream no longer exists"
	SyncReasonBranchNotTrackingUpstream   = "branch is not tracking an upstream"
	SyncReasonBranchHasLocalCommitsToPush = "branch has local commits to push"
	SyncReasonAlreadyUpToDate             = "already up to date"
)

// ExecuteSyncPlanWithCallbacks executes a planned sync and invokes onStart
// before each repo action begins and onComplete after each repo action ends.
func (e *Engine) ExecuteSyncPlanWithCallbacks(ctx context.Context, plan []SyncResult, opts SyncOptions, onStart SyncStartCallback, onComplete SyncResultCallback) ([]SyncResult, error) {
	if e.registry == nil {
		return nil, errors.New("registry not loaded")
	}

	if opts.ContinueOnError {
		return e.executeSyncPlanConcurrent(ctx, plan, opts, onStart, onComplete), nil
	}
	return e.executeSyncPlanSequential(ctx, plan, opts, onStart, onComplete), nil
}

func (e *Engine) executeSyncPlanSequential(ctx context.Context, plan []SyncResult, opts SyncOptions, onStart SyncStartCallback, onComplete SyncResultCallback) []SyncResult {
	_, timeoutSeconds := e.syncRuntime(opts)
	results := make([]SyncResult, 0, len(plan))
	for _, item := range plan {
		if onStart != nil {
			onStart(item)
		}
		// Non-dry-run execution only applies actions that were explicitly planned.
		if !item.Planned {
			results = append(results, item)
			if onComplete != nil {
				onComplete(item)
			}
			if shouldStopSyncExecution(item, opts) {
				break
			}
			continue
		}

		executed := e.executePlannedSyncItemWithTimeout(ctx, item, timeoutSeconds)
		e.logSyncFailureHint(executed)
		results = append(results, executed)
		if onComplete != nil {
			onComplete(executed)
		}
		if shouldStopSyncExecution(executed, opts) {
			break
		}
	}

	sortSyncResults(results)
	return results
}

func (e *Engine) executeSyncPlanConcurrent(ctx context.Context, plan []SyncResult, opts SyncOptions, onStart SyncStartCallback, onComplete SyncResultCallback) []SyncResult {
	concurrency, timeoutSeconds := e.syncRuntime(opts)
	sem := make(chan struct{}, concurrency)
	out := make(chan SyncResult, workerChannelBufferSize(len(plan), concurrency))
	spawned := 0
	results := make([]SyncResult, 0, len(plan))

	for _, item := range plan {
		if onStart != nil {
			onStart(item)
		}
		// Only planned actions are executed. Precomputed non-dry-run items pass through.
		if !item.Planned {
			results = append(results, item)
			if onComplete != nil {
				onComplete(item)
			}
			continue
		}
		sem <- struct{}{}
		spawned++
		go func(item SyncResult) {
			res := e.executePlannedSyncItemWithTimeout(ctx, item, timeoutSeconds)
			e.logSyncFailureHint(res)
			<-sem
			out <- res
		}(item)
	}

	for i := 0; i < spawned; i++ {
		res := <-out
		results = append(results, res)
		if onComplete != nil {
			onComplete(res)
		}
	}
	sortSyncResults(results)
	return results
}

// executePlannedSyncItemWithTimeout executes one planned item under the
// per-repository timeout. Both executors go through here so --timeout bounds
// every step, clones included, whether or not --continue-on-error is set.
func (e *Engine) executePlannedSyncItemWithTimeout(ctx context.Context, item SyncResult, timeoutSeconds int) SyncResult {
	if timeoutSeconds <= 0 {
		return e.executePlannedSyncItem(ctx, item)
	}
	repoCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSeconds)*time.Second)
	defer cancel()
	return e.executePlannedSyncItem(repoCtx, item)
}

func shouldStopSyncExecution(result SyncResult, opts SyncOptions) bool {
	return !result.OK && !opts.ContinueOnError
}

func (e *Engine) executePlannedSyncItem(ctx context.Context, item SyncResult) SyncResult {
	executed := item
	executed.Error = ""
	executed.ErrorClass = ""

	// A planned item must carry at least one step. steps is unexported, so the
	// planner is the only thing that can populate it; an empty slice means a
	// corrupt/invalid plan rather than a legitimate no-op. Fail fast instead of
	// silently reporting success and keeping a planned_* outcome.
	if len(item.steps) == 0 {
		executed.OK = false
		executed.Outcome = SyncOutcomeFailedInvalid
		executed.Error = "planned sync item has no steps"
		executed.ErrorClass = "invalid"
		return executed
	}

	if item.steps[0] == syncStepClone {
		return e.executePlannedClone(ctx, executed)
	}
	result := e.executePlannedNonClone(ctx, executed)
	// A successfully executed skip-local-update item is still a skip: its fetch
	// step ran, but no local update was applied. Restore the planner's
	// user-facing skip message/class that we cleared above so the sync table's
	// ERROR/ERROR_CLASS columns keep reporting the skip reason rather than going
	// blank after plan execution. A local-update plan that re-decided after its
	// fetch has already set the message for the reason that applied.
	if result.OK && result.Outcome == SyncOutcomeSkippedLocalUpdate && result.Error == "" {
		result.Error = item.Error
		result.ErrorClass = item.ErrorClass
	}
	return result
}

func (e *Engine) executePlannedClone(ctx context.Context, executed SyncResult) SyncResult {
	entry := findRegistryEntryForSyncResult(e.registry, executed)
	if entry == nil {
		executed.OK = false
		executed.Outcome = SyncOutcomeFailedInvalid
		executed.Error = "registry entry not found for planned clone"
		executed.ErrorClass = "invalid"
		return executed
	}
	if err := e.adapter.Clone(ctx, strings.TrimSpace(entry.RemoteURL), entry.Path, strings.TrimSpace(entry.Branch), entry.Type == "mirror"); err != nil {
		executed.OK = false
		executed.Outcome = SyncOutcomeFailedCheckoutMissing
		executed.Error = err.Error()
		executed.ErrorClass = e.classifier.ClassifyError(err)
		return executed
	}
	executed.OK = true
	executed.Outcome = SyncOutcomeCheckoutMissing
	entry.Status = registry.StatusPresent
	entry.LastSeen = time.Now()
	e.replaceRegistryEntry(*entry)
	return executed
}

func (e *Engine) executePlannedNonClone(ctx context.Context, executed SyncResult) SyncResult {
	if executed.localUpdate != nil {
		return e.executePlannedLocalUpdate(ctx, executed)
	}
	return e.runPlannedSteps(ctx, executed, executed.steps)
}

// executePlannedLocalUpdate runs an --update-local plan. Its local-update steps
// were chosen from pre-fetch state, which the fetch can invalidate: an
// up-to-date branch can turn out to be behind, or an ahead branch diverged. So
// the repository is re-inspected after the fetch and the remaining steps are
// re-derived with the same policy, as the direct apply path does.
func (e *Engine) executePlannedLocalUpdate(ctx context.Context, executed SyncResult) SyncResult {
	if executed.steps[0] != syncStepFetch {
		executed.OK = false
		executed.Outcome = SyncOutcomeFailedInvalid
		executed.Error = fmt.Sprintf("local-update plan must start with a fetch, got %v", executed.steps[0])
		executed.ErrorClass = "invalid"
		return executed
	}
	// The plan's skip reason was a pre-fetch preview. Drop it so a failed fetch
	// or inspection does not report a skip that never happened; the post-fetch
	// decision sets it again when the update really is skipped.
	executed.SkipReason = ""
	if err := e.adapter.Fetch(ctx, executed.Path); err != nil {
		return e.failedPlannedSyncResult(executed, SyncOutcomeFailedFetch, err)
	}
	status, err := e.InspectRepo(ctx, executed.Path)
	if err != nil {
		return e.failedPlannedSyncResult(executed, SyncOutcomeFailedInspect, err)
	}
	decision := executed.localUpdate.decide(status)
	executed.steps = decision.steps
	executed.Action = decision.action
	executed.SkipReason = decision.skipReason
	if decision.skipReason != "" {
		executed.OK = true
		executed.Outcome = SyncOutcomeSkippedLocalUpdate
		executed.Error = SyncErrorSkippedLocalUpdatePrefix + decision.skipReason
		executed.ErrorClass = "skipped"
		return executed
	}
	// The fetch already ran; reset any planned skip so the outcome is derived
	// from the steps actually performed.
	executed.Outcome = SyncOutcomeFetched
	return e.runPlannedSteps(ctx, executed, decision.steps[1:])
}

// runPlannedSteps performs steps for executed, whose steps field holds the
// item's full step list for outcome reporting.
func (e *Engine) runPlannedSteps(ctx context.Context, executed SyncResult, steps []syncStep) SyncResult {
	stashed := false
	for _, step := range steps {
		switch step {
		case syncStepFetch:
			if err := e.adapter.Fetch(ctx, executed.Path); err != nil {
				return e.failedPlannedSyncResult(executed, SyncOutcomeFailedFetch, err)
			}
		case syncStepStashPush:
			created, err := e.adapter.StashPush(ctx, executed.Path, preRebaseStashMessage)
			if err != nil {
				return e.failedPlannedSyncResult(executed, SyncOutcomeFailedStash, err)
			}
			stashed = created
		case syncStepPullRebase:
			if err := e.adapter.PullRebase(ctx, executed.Path); err != nil {
				return e.failedPlannedSyncResult(executed, SyncOutcomeFailedRebase, err)
			}
		case syncStepStashPop:
			// Only pop when a stash was actually created above.
			if !stashed {
				continue
			}
			if err := e.adapter.StashPop(ctx, executed.Path); err != nil {
				return e.failedPlannedSyncResult(executed, SyncOutcomeFailedStashPop, err)
			}
		case syncStepPush:
			if err := e.adapter.Push(ctx, executed.Path); err != nil {
				return e.failedPlannedSyncResult(executed, SyncOutcomeFailedPush, err)
			}
		default:
			// An unrecognized step means a corrupt plan or a new step type added
			// without executor support. Fail fast rather than silently skipping
			// the work and reporting success.
			executed.OK = false
			executed.Outcome = SyncOutcomeFailedInvalid
			executed.Error = fmt.Sprintf("unrecognized sync step %v in plan", step)
			executed.ErrorClass = "invalid"
			return executed
		}
	}
	executed.OK = true
	executed.Outcome = executedNonCloneOutcome(executed, stashed)
	return executed
}

// executedNonCloneOutcome maps a successfully executed non-clone plan to its
// reported outcome. Skip-local-update plans still run their fetch step but must
// report the skip (with its reason preserved). Otherwise the terminal outcome is
// that of the last outcome-bearing step performed (fetch < rebase < push in plan
// order), matching the sequential semantics of the direct apply path.
func executedNonCloneOutcome(item SyncResult, stashed bool) OutcomeKind {
	if item.Outcome == SyncOutcomeSkippedLocalUpdate {
		return SyncOutcomeSkippedLocalUpdate
	}
	outcome := item.Outcome
	for _, s := range item.steps {
		switch s {
		case syncStepFetch:
			outcome = SyncOutcomeFetched
		case syncStepPullRebase:
			outcome = outcomeForRebase(stashed)
		case syncStepPush:
			outcome = SyncOutcomePushed
		}
	}
	return outcome
}

func (e *Engine) failedPlannedSyncResult(executed SyncResult, outcome OutcomeKind, err error) SyncResult {
	executed.OK = false
	executed.Outcome = outcome
	executed.ErrorClass = e.classifier.ClassifyError(err)
	executed.Error = syncFailureMessage(outcome, executed.ErrorClass, err)
	return executed
}

func syncFailureMessage(outcome OutcomeKind, class string, err error) string {
	if outcome == SyncOutcomeFailedFetch {
		switch class {
		case "auth":
			return SyncErrorFetchAuth
		case "network":
			return SyncErrorFetchNetwork
		case "timeout":
			return SyncErrorFetchTimeout
		case "corrupt":
			return SyncErrorFetchCorrupt
		case "missing_remote":
			return SyncErrorFetchMissingRemote
		default:
			return SyncErrorFetchFailed
		}
	}
	return err.Error()
}

// localUpdateCapable defines the interface for adapters that support local update capabilities.
type localUpdateCapable interface {
	SupportsLocalUpdate(context.Context, string) (bool, string, error)
	FetchAction(context.Context, string) (string, error)
}

func supportsLocalUpdate(ctx context.Context, adapter vcs.Adapter, dir string) (bool, string, error) {
	capable, ok := adapter.(localUpdateCapable)
	if !ok {
		return true, "", nil
	}
	return capable.SupportsLocalUpdate(ctx, dir)
}

func syncFetchAction(ctx context.Context, adapter vcs.Adapter, dir string) string {
	provider, ok := adapter.(localUpdateCapable)
	if !ok {
		return "git fetch --all --prune --prune-tags --no-recurse-submodules"
	}
	action, err := provider.FetchAction(ctx, dir)
	if err != nil || strings.TrimSpace(action) == "" {
		return "git fetch --all --prune --prune-tags --no-recurse-submodules"
	}
	return action
}

// Sync runs fetch/prune on repos matching the filter.
func (e *Engine) Sync(ctx context.Context, opts SyncOptions) ([]SyncResult, error) {
	if e.registry == nil {
		return nil, errors.New("registry not loaded")
	}

	concurrency, timeoutSeconds := e.syncRuntime(opts)
	// Snapshot entries so concurrent sync workers do not race on shared slices.
	entries := append([]registry.Entry(nil), e.registry.Entries...)
	if !opts.ContinueOnError {
		return e.syncSequentialStopOnError(ctx, opts, entries)
	}

	sem := make(chan struct{}, concurrency)
	out := make(chan SyncResult, workerChannelBufferSize(len(entries), concurrency))
	spawned := 0
	results := make([]SyncResult, 0, len(entries))

	for _, entry := range entries {
		queue, cached, immediate := e.prepareSyncEntry(ctx, entry, opts, timeoutSeconds)
		if immediate != nil {
			results = append(results, *immediate)
		}
		if !queue {
			continue
		}
		sem <- struct{}{}
		spawned++
		go func(entry registry.Entry, cached *model.RepoStatus) {
			res := e.runSyncEntry(ctx, entry, opts, timeoutSeconds, cached)
			<-sem
			out <- res
		}(entry, cached)
	}

	for i := 0; i < spawned; i++ {
		res := <-out
		e.logSyncFailureHint(res)
		results = append(results, res)
	}
	sortSyncResults(results)
	return results, nil
}

// workerChannelBufferSize returns a bounded buffer size for the sync worker
// channel. For small registries the buffer equals entryCount; for large
// registries it is capped at max(2*concurrency, 64) to avoid unbounded
// memory allocation.
func workerChannelBufferSize(entryCount, concurrency int) int {
	if entryCount <= 0 {
		return workerChannelBufferMin
	}
	cap := max(2*concurrency, 64)
	return min(entryCount, cap)
}

func (e *Engine) syncRuntime(opts SyncOptions) (int, int) {
	defaults := config.DefaultConfig().Defaults

	concurrency := opts.Concurrency
	if concurrency <= 0 {
		if e.cfg != nil && e.cfg.Defaults.Concurrency > 0 {
			concurrency = e.cfg.Defaults.Concurrency
		} else {
			concurrency = defaults.Concurrency
		}
		if concurrency <= 0 {
			concurrency = 4
		}
	}
	timeoutSeconds := opts.Timeout
	if timeoutSeconds <= 0 {
		if e.cfg != nil && e.cfg.Defaults.TimeoutSeconds > 0 {
			timeoutSeconds = e.cfg.Defaults.TimeoutSeconds
		} else {
			timeoutSeconds = defaults.TimeoutSeconds
		}
	}
	return concurrency, timeoutSeconds
}

func (e *Engine) syncSequentialStopOnError(ctx context.Context, opts SyncOptions, entries []registry.Entry) ([]SyncResult, error) {
	// Preserve deterministic "stop on first failure" semantics with direct
	// per-entry execution (no goroutines/channels in this path).
	_, timeoutSeconds := e.syncRuntime(opts)
	results := make([]SyncResult, 0, len(entries))
	for _, entry := range entries {
		queue, cached, immediate := e.prepareSyncEntry(ctx, entry, opts, timeoutSeconds)
		if immediate != nil {
			results = append(results, *immediate)
			if !immediate.OK {
				sortSyncResults(results)
				return results, nil
			}
		}
		if !queue {
			continue
		}
		res := e.runSyncEntry(ctx, entry, opts, timeoutSeconds, cached)
		e.logSyncFailureHint(res)
		results = append(results, res)
		if !res.OK {
			sortSyncResults(results)
			return results, nil
		}
	}
	sortSyncResults(results)
	return results, nil
}

// prepareSyncEntry decides whether entry should be queued for sync work. When an
// inspect-based filter forces a live inspection it returns that *model.RepoStatus
// (otherwise nil) so runSyncEntry can reuse it instead of inspecting the repo a
// second time.
func (e *Engine) prepareSyncEntry(ctx context.Context, entry registry.Entry, opts SyncOptions, timeoutSeconds int) (bool, *model.RepoStatus, *SyncResult) {
	if opts.Filter == FilterMissing && entry.Status != registry.StatusMissing {
		return false, nil, nil
	}
	if entry.Status == registry.StatusMissing {
		res := e.handleMissingSyncEntry(ctx, entry, opts)
		return false, nil, &res
	}
	if opts.Filter == FilterGone && entry.Status != registry.StatusPresent {
		return false, nil, nil
	}
	inspectCtx := ctx
	if timeoutSeconds > 0 {
		var cancel context.CancelFunc
		inspectCtx, cancel = context.WithTimeout(ctx, time.Duration(timeoutSeconds)*time.Second)
		defer cancel()
	}
	matches, inspected, inspectFailure := e.syncEntryMatchesInspectFilter(inspectCtx, entry, opts)
	if inspectFailure != nil {
		return false, nil, inspectFailure
	}
	if !matches {
		return false, nil, nil
	}
	if strings.TrimSpace(entry.RemoteURL) == "" {
		res := SyncResult{
			RepoID:     entry.RepoID,
			Path:       entry.Path,
			Outcome:    SyncOutcomeSkippedNoUpstream,
			OK:         true,
			ErrorClass: "skipped",
			Error:      SyncErrorSkippedNoUpstream,
		}
		return false, nil, &res
	}
	return true, inspected, nil
}

// syncEntryMatchesInspectFilter reports whether entry matches opts.Filter. For
// inspect-based filters it returns the *model.RepoStatus it inspected so callers
// can reuse it (e.g. to avoid a second `git remote prune --dry-run` round during
// planning); the status is nil for non-inspect filters and on inspect failure.
func (e *Engine) syncEntryMatchesInspectFilter(ctx context.Context, entry registry.Entry, opts SyncOptions) (bool, *model.RepoStatus, *SyncResult) {
	if !filterRequiresInspect(opts.Filter) {
		// Non-inspect filters (all/errors/missing) match without a live inspect,
		// but an unknown filter must fail closed rather than matching every repo.
		if !isKnownFilterKind(opts.Filter) {
			return false, nil, nil
		}
		return true, nil, nil
	}
	status, err := e.InspectRepo(ctx, entry.Path)
	if err != nil {
		failure := inspectFailureResult(entry, err, e.classifier)
		return false, nil, &failure
	}
	switch opts.Filter {
	case FilterDirty:
		return status.Worktree != nil && status.Worktree.Dirty, status, nil
	case FilterClean:
		// Aligned with filterStatus: a repo with no worktree (e.g. bare) is not
		// reported as clean, so both filter paths agree on the same repo set.
		return status.Worktree != nil && !status.Worktree.Dirty, status, nil
	case FilterGone:
		return status.Tracking.Status == model.TrackingGone, status, nil
	case FilterDiverged:
		return status.Tracking.Status == model.TrackingDiverged, status, nil
	case FilterBehind:
		return status.Tracking.Status == model.TrackingBehind, status, nil
	case FilterAhead:
		return status.Tracking.Status == model.TrackingAhead, status, nil
	case FilterEqual:
		return status.Tracking.Status == model.TrackingEqual, status, nil
	case FilterRemoteMismatch:
		return hasRemoteMismatch(*status, entry, e.normalizer), status, nil
	default:
		// Fail closed: an unknown inspect filter must not match every repo.
		return false, status, nil
	}
}

func filterRequiresInspect(kind FilterKind) bool {
	switch kind {
	case FilterDirty, FilterClean, FilterGone, FilterDiverged,
		FilterBehind, FilterAhead, FilterEqual, FilterRemoteMismatch:
		return true
	default:
		return false
	}
}

func (e *Engine) handleMissingSyncEntry(ctx context.Context, entry registry.Entry, opts SyncOptions) SyncResult {
	if !opts.CheckoutMissing {
		return SyncResult{RepoID: entry.RepoID, Path: entry.Path, Outcome: SyncOutcomeSkippedMissing, OK: false, Error: SyncErrorMissing}
	}
	// Missing entries are recoverable only when we have enough material to
	// perform a fresh clone into the recorded path.
	remoteURL := strings.TrimSpace(entry.RemoteURL)
	if remoteURL == "" {
		return SyncResult{
			RepoID:     entry.RepoID,
			Path:       entry.Path,
			Outcome:    SyncOutcomeFailedInvalid,
			OK:         false,
			Error:      SyncErrorMissingRemoteForCheckout,
			ErrorClass: "invalid",
		}
	}
	mirror := entry.Type == "mirror"
	branch := strings.TrimSpace(entry.Branch)
	if !mirror && branch == "" {
		return SyncResult{
			RepoID:     entry.RepoID,
			Path:       entry.Path,
			Outcome:    SyncOutcomeSkippedNoUpstream,
			OK:         true,
			ErrorClass: "skipped",
			Error:      SyncErrorSkippedNoUpstream,
		}
	}
	action := "git clone"
	if mirror {
		action += " --mirror"
	} else if branch != "" {
		action += " --branch " + branch + " --single-branch"
	}
	action += " " + remoteURL + " " + entry.Path
	if opts.DryRun {
		// Dry-run reports the exact git action string that a live run would execute.
		return SyncResult{
			RepoID:  entry.RepoID,
			Path:    entry.Path,
			Outcome: SyncOutcomePlannedCheckout,
			OK:      true,
			Error:   SyncErrorDryRun,
			Action:  action,
			Planned: true,
			steps:   []syncStep{syncStepClone},
		}
	}
	if err := e.adapter.Clone(ctx, remoteURL, entry.Path, branch, mirror); err != nil {
		return SyncResult{
			RepoID:     entry.RepoID,
			Path:       entry.Path,
			Outcome:    SyncOutcomeFailedCheckoutMissing,
			OK:         false,
			Error:      err.Error(),
			ErrorClass: e.classifier.ClassifyError(err),
			Action:     action,
		}
	}
	entry.Status = registry.StatusPresent
	entry.LastSeen = time.Now()
	e.replaceRegistryEntry(entry)
	return SyncResult{RepoID: entry.RepoID, Path: entry.Path, Outcome: SyncOutcomeCheckoutMissing, OK: true, Action: action}
}

// runSyncEntry executes (or plans) sync work for entry. cached carries the
// inspection prepareSyncEntry already performed for inspect-based filters, or nil;
// downstream paths reuse it instead of inspecting the same repo again.
func (e *Engine) runSyncEntry(ctx context.Context, entry registry.Entry, opts SyncOptions, timeoutSeconds int, cached *model.RepoStatus) SyncResult {
	repoCtx := ctx
	if timeoutSeconds > 0 {
		var cancel context.CancelFunc
		repoCtx, cancel = context.WithTimeout(ctx, time.Duration(timeoutSeconds)*time.Second)
		defer cancel()
	}
	if opts.DryRun {
		return e.runSyncDryRun(repoCtx, entry, opts, cached)
	}
	return e.runSyncApply(repoCtx, entry, opts, cached)
}

func (e *Engine) runSyncDryRun(ctx context.Context, entry registry.Entry, opts SyncOptions, cached *model.RepoStatus) SyncResult {
	fetchAction := syncFetchAction(ctx, e.adapter, entry.Path)
	remoteTrackingRefs := model.RemoteTrackingRefStatus{}
	if !opts.UpdateLocal {
		// Reuse the inspection an inspect-based filter already ran for this repo
		// rather than issuing a second `git remote prune --dry-run` round.
		if cached != nil {
			remoteTrackingRefs = cached.RemoteTrackingRefs
		} else {
			remoteTrackingRefs = e.inspectRemoteTrackingRefs(ctx, entry.Path, nil)
		}
	}
	withRemoteTrackingRefs := func(result SyncResult) SyncResult {
		result.RemoteTrackingRefs = remoteTrackingRefs
		return result
	}

	// skippedLocalUpdate builds a plan that still fetches but intentionally skips
	// the local update. The fetch step is retained (and Planned=true) so that
	// --update-local never fetches fewer repos than a plain sync, while the
	// reported outcome preserves the typed skip reason.
	skippedLocalUpdate := func(reason string) SyncResult {
		return withRemoteTrackingRefs(SyncResult{
			RepoID:     entry.RepoID,
			Path:       entry.Path,
			Outcome:    SyncOutcomeSkippedLocalUpdate,
			OK:         true,
			ErrorClass: "skipped",
			Error:      SyncErrorSkippedLocalUpdatePrefix + reason,
			Action:     fetchAction,
			SkipReason: reason,
			Planned:    true,
			steps:      []syncStep{syncStepFetch},
		})
	}

	if !opts.UpdateLocal {
		return withRemoteTrackingRefs(SyncResult{
			RepoID:  entry.RepoID,
			Path:    entry.Path,
			Outcome: SyncOutcomePlannedFetch,
			OK:      true,
			Error:   SyncErrorDryRun,
			Action:  fetchAction,
			Planned: true,
			steps:   []syncStep{syncStepFetch},
		})
	}

	supported, reason, err := supportsLocalUpdate(ctx, e.adapter, entry.Path)
	if err != nil {
		return inspectFailureResult(entry, err, e.classifier)
	}
	if !supported {
		return skippedLocalUpdate(reason)
	}
	// We still inspect during dry-run so skip reasons and planned actions
	// match live execution as closely as possible, reusing an inspect-based
	// filter's earlier inspection when one is available.
	status := cached
	if status == nil {
		var err error
		status, err = e.InspectRepo(ctx, entry.Path)
		if err != nil {
			return inspectFailureResult(entry, err, e.classifier)
		}
	}
	remoteTrackingRefs = status.RemoteTrackingRefs
	// The decision below reflects pre-fetch state. It is what a dry run reports;
	// the executor re-decides with this policy once the fetch has run.
	policy := &localUpdatePolicy{
		fetchAction: fetchAction,
		pushLocal:   opts.PushLocal,
		pull:        pullRebasePolicy(opts),
	}
	decision := policy.decide(status)
	if decision.skipReason != "" {
		plan := skippedLocalUpdate(decision.skipReason)
		plan.localUpdate = policy
		return plan
	}
	outcome := SyncOutcomePlannedFetch
	if decision.push {
		outcome = SyncOutcomePlannedPush
	}
	return withRemoteTrackingRefs(SyncResult{
		RepoID:      entry.RepoID,
		Path:        entry.Path,
		Outcome:     outcome,
		OK:          true,
		Error:       SyncErrorDryRun,
		Action:      decision.action,
		Planned:     true,
		steps:       decision.steps,
		localUpdate: policy,
	})
}

func pullRebasePolicy(opts SyncOptions) PullRebasePolicyOptions {
	return PullRebasePolicyOptions{
		RebaseDirty:          opts.RebaseDirty,
		Force:                opts.Force,
		ProtectedBranches:    opts.ProtectedBranches,
		AllowProtectedRebase: opts.AllowProtectedRebase,
	}
}

func (e *Engine) runSyncApply(ctx context.Context, entry registry.Entry, opts SyncOptions, cached *model.RepoStatus) SyncResult {
	if opts.Filter == FilterGone {
		// The gone filter already inspected this repo during prepareSyncEntry;
		// reuse that result instead of inspecting a second time.
		status := cached
		if status == nil {
			var err error
			status, err = e.InspectRepo(ctx, entry.Path)
			if err != nil {
				return inspectFailureResult(entry, err, e.classifier)
			}
		}
		if status.Tracking.Status != model.TrackingGone {
			return SyncResult{RepoID: entry.RepoID, Path: entry.Path, Outcome: SyncOutcomeSkipped, OK: true, Error: SyncErrorSkipped}
		}
	}
	if err := e.adapter.Fetch(ctx, entry.Path); err != nil {
		class := e.classifier.ClassifyError(err)
		return SyncResult{
			RepoID:     entry.RepoID,
			Path:       entry.Path,
			Outcome:    SyncOutcomeFailedFetch,
			OK:         false,
			Error:      syncFailureMessage(SyncOutcomeFailedFetch, class, err),
			ErrorClass: class,
		}
	}
	if !opts.UpdateLocal {
		return SyncResult{RepoID: entry.RepoID, Path: entry.Path, Outcome: SyncOutcomeFetched, OK: true}
	}
	supported, reason, err := supportsLocalUpdate(ctx, e.adapter, entry.Path)
	if err != nil {
		return inspectFailureResult(entry, err, e.classifier)
	}
	if !supported {
		return SyncResult{
			RepoID:     entry.RepoID,
			Path:       entry.Path,
			Outcome:    SyncOutcomeSkippedLocalUpdate,
			OK:         true,
			ErrorClass: "skipped",
			Error:      SyncErrorSkippedLocalUpdatePrefix + reason,
			SkipReason: reason,
		}
	}
	status, err := e.InspectRepo(ctx, entry.Path)
	if err != nil {
		return inspectFailureResult(entry, err, e.classifier)
	}
	decision := localUpdatePolicy{pushLocal: opts.PushLocal, pull: pullRebasePolicy(opts)}.decide(status)
	if decision.push {
		if err := e.adapter.Push(ctx, entry.Path); err != nil {
			return SyncResult{
				RepoID:     entry.RepoID,
				Path:       entry.Path,
				Outcome:    SyncOutcomeFailedPush,
				OK:         false,
				Error:      err.Error(),
				ErrorClass: e.classifier.ClassifyError(err),
				Action:     "git push",
			}
		}
		return SyncResult{
			RepoID:  entry.RepoID,
			Path:    entry.Path,
			Outcome: SyncOutcomePushed,
			OK:      true,
			Action:  "git push",
		}
	}
	if reason := decision.skipReason; reason != "" {
		return SyncResult{
			RepoID:     entry.RepoID,
			Path:       entry.Path,
			Outcome:    SyncOutcomeSkippedLocalUpdate,
			OK:         true,
			ErrorClass: "skipped",
			Error:      SyncErrorSkippedLocalUpdatePrefix + reason,
			SkipReason: reason,
		}
	}
	return e.runSyncRebaseApply(ctx, entry, status, opts.RebaseDirty)
}

func (e *Engine) runSyncRebaseApply(ctx context.Context, entry registry.Entry, status *model.RepoStatus, rebaseDirty bool) SyncResult {
	action := "git pull --rebase --no-recurse-submodules"
	stashed := false
	var err error
	if rebaseDirty && status.Worktree != nil && status.Worktree.Dirty {
		// Stash only when needed so we do not create unnecessary stash entries.
		stashed, err = e.adapter.StashPush(ctx, entry.Path, "repokeeper: pre-rebase stash")
		if err != nil {
			return SyncResult{
				RepoID:     entry.RepoID,
				Path:       entry.Path,
				Outcome:    SyncOutcomeFailedStash,
				OK:         false,
				Error:      err.Error(),
				ErrorClass: e.classifier.ClassifyError(err),
				Action:     "git stash push -u -m \"repokeeper: pre-rebase stash\"",
			}
		}
		if stashed {
			action = "git stash push -u -m \"repokeeper: pre-rebase stash\" && " + action
		}
	}
	if err := e.adapter.PullRebase(ctx, entry.Path); err != nil {
		return SyncResult{
			RepoID:     entry.RepoID,
			Path:       entry.Path,
			Outcome:    SyncOutcomeFailedRebase,
			OK:         false,
			Error:      err.Error(),
			ErrorClass: e.classifier.ClassifyError(err),
			Action:     action,
		}
	}
	if stashed {
		if err := e.adapter.StashPop(ctx, entry.Path); err != nil {
			return SyncResult{
				RepoID:     entry.RepoID,
				Path:       entry.Path,
				Outcome:    SyncOutcomeFailedStashPop,
				OK:         false,
				Error:      err.Error(),
				ErrorClass: e.classifier.ClassifyError(err),
				Action:     action + " && git stash pop",
			}
		}
		action += " && git stash pop"
	}
	return SyncResult{
		RepoID:  entry.RepoID,
		Path:    entry.Path,
		Outcome: outcomeForRebase(stashed),
		OK:      true,
		Action:  action,
	}
}

func inspectFailureResult(entry registry.Entry, err error, classifier vcs.ErrorClassifier) SyncResult {
	if classifier == nil {
		classifier = vcs.NewGitErrorClassifier()
	}
	return SyncResult{
		RepoID:     entry.RepoID,
		Path:       entry.Path,
		Outcome:    SyncOutcomeFailedInspect,
		OK:         false,
		Error:      err.Error(),
		ErrorClass: classifier.ClassifyError(err),
	}
}

// PullRebasePolicyOptions controls branch/worktree safety checks before rebase.
type PullRebasePolicyOptions struct {
	RebaseDirty          bool
	Force                bool
	ProtectedBranches    []string
	AllowProtectedRebase bool
}

func pullRebaseSkipReason(status *model.RepoStatus, opts PullRebasePolicyOptions) string {
	// This function is intentionally ordered from hard-safety checks to
	// state-based policy checks so callers get stable, actionable reasons.
	if status == nil {
		return SyncReasonUnknownStatus
	}
	if status.Bare {
		return SyncReasonBareRepository
	}
	if status.Head.Detached {
		return SyncReasonDetachedHead
	}
	if matchesProtectedBranch(status.Head.Branch, opts.ProtectedBranches) && !opts.AllowProtectedRebase {
		return fmt.Sprintf("branch %q is protected", status.Head.Branch)
	}
	if status.Worktree == nil {
		return SyncReasonDirtyStateUnknown
	}
	if status.Worktree.Dirty && !opts.RebaseDirty {
		return SyncReasonDirtyWorkingTree
	}
	if status.Tracking.Status == model.TrackingGone {
		return SyncReasonUpstreamNoLongerExists
	}
	if status.Tracking.Upstream == "" || status.Tracking.Status == model.TrackingNone {
		return SyncReasonBranchNotTrackingUpstream
	}
	if status.Tracking.Status == model.TrackingAhead {
		return SyncReasonBranchHasLocalCommitsToPush
	}
	if status.Tracking.Status == model.TrackingDiverged && !opts.Force {
		return "branch has diverged (use --force to rebase anyway)"
	}
	if status.Tracking.Status == model.TrackingEqual {
		return SyncReasonAlreadyUpToDate
	}
	return ""
}

func matchesProtectedBranch(branch string, patterns []string) bool {
	branch = strings.TrimSpace(branch)
	if branch == "" {
		return false
	}
	for _, pattern := range patterns {
		p := strings.TrimSpace(pattern)
		if p == "" {
			continue
		}
		if ok, err := path.Match(p, branch); err == nil && ok {
			return true
		}
	}
	return false
}

func outcomeForRebase(stashed bool) OutcomeKind {
	if stashed {
		return SyncOutcomeStashedRebased
	}
	return SyncOutcomeRebased
}

// InspectRepo gathers the full status for a single repository path.
func (e *Engine) InspectRepo(ctx context.Context, path string) (*model.RepoStatus, error) {
	status, err := e.inspectRepoCore(ctx, path)
	if err != nil {
		return nil, err
	}
	if e.registry != nil {
		if entry := e.registry.FindEntry(status.RepoID, status.Path); entry != nil {
			registry.SeedRepoMetadataStatus(*entry, status)
		}
	}
	repometa.Apply(status)
	return status, nil
}

func (e *Engine) inspectRepoCore(ctx context.Context, path string) (*model.RepoStatus, error) {
	bare, _ := e.adapter.IsBare(ctx, path)

	remotes, err := e.adapter.Remotes(ctx, path)
	if err != nil {
		return nil, err
	}
	var remoteNames []string
	for _, r := range remotes {
		remoteNames = append(remoteNames, r.Name)
	}
	remoteTrackingRefs := e.inspectRemoteTrackingRefs(ctx, path, remoteNames)
	primary := e.adapter.PrimaryRemote(remoteNames)
	var remoteURL string
	for _, r := range remotes {
		if r.Name == primary {
			remoteURL = r.URL
			break
		}
	}
	repoID := e.adapter.NormalizeURL(remoteURL)
	if repoID == "" {
		repoID = "local:" + filepath.ToSlash(path)
	}

	head, err := e.adapter.Head(ctx, path)
	if err != nil {
		return nil, err
	}
	var worktree *model.Worktree
	if !bare {
		worktree, err = e.adapter.WorktreeStatus(ctx, path)
		if err != nil {
			return nil, err
		}
	}
	tracking := model.Tracking{Status: model.TrackingNone}
	if !bare {
		tracking, err = e.adapter.TrackingStatus(ctx, path)
		if err != nil {
			return nil, err
		}
	}
	hasSubmodules, subErr := e.adapter.HasSubmodules(ctx, path)
	if subErr != nil {
		e.logger.Warnf("HasSubmodules check failed for %s: %v", path, subErr)
	}

	localBranches := e.inspectLocalBranches(ctx, path, primary, repoID, head, tracking, bare)

	status := &model.RepoStatus{
		RepoID:             repoID,
		Path:               path,
		Bare:               bare,
		Remotes:            remotes,
		PrimaryRemote:      primary,
		Head:               head,
		Worktree:           worktree,
		Tracking:           tracking,
		Submodules:         model.Submodules{HasSubmodules: hasSubmodules},
		RemoteTrackingRefs: remoteTrackingRefs,
		LocalBranches:      localBranches,
	}
	return status, nil
}

func (e *Engine) inspectRemoteTrackingRefs(ctx context.Context, path string, remoteNames []string) model.RemoteTrackingRefStatus {
	inspector, ok := e.adapter.(vcs.RemoteTrackingRefInspector)
	if !ok {
		return model.RemoteTrackingRefStatus{}
	}
	if remoteNames == nil {
		remotes, err := e.adapter.Remotes(ctx, path)
		if err != nil {
			return model.RemoteTrackingRefStatus{InspectionError: err.Error()}
		}
		remoteNames = make([]string, 0, len(remotes))
		for _, remote := range remotes {
			remoteNames = append(remoteNames, remote.Name)
		}
	}
	refs, err := inspector.StaleRemoteTrackingRefs(ctx, path, remoteNames)
	if err != nil {
		if e.logger != nil {
			e.logger.Warnf("stale remote-tracking ref inspection failed for %s: %v", path, err)
		}
		return model.RemoteTrackingRefStatus{InspectionError: err.Error()}
	}
	return model.RemoteTrackingRefStatus{StaleCount: len(refs), Stale: refs}
}

func (e *Engine) upsertRegistryEntry(entry registry.Entry) {
	e.registryMu.Lock()
	defer e.registryMu.Unlock()
	if e.registry == nil {
		e.registry = &registry.Registry{}
	}
	e.registry.Upsert(entry)
}

// upsertScannedEntry saves a discovered checkout together with the metadata
// state read from it. When that state could not be observed, a snapshot saved
// earlier is kept; without one the read failure is saved, so it stays visible.
func (e *Engine) upsertScannedEntry(entry registry.Entry, status model.RepoStatus, metadataObserved bool) {
	e.registryMu.Lock()
	defer e.registryMu.Unlock()
	if metadataObserved {
		registry.StoreRepoMetadataStatus(&entry, status)
		e.registry.UpsertWithRepoMetadata(entry)
		return
	}
	e.registry.Upsert(entry)
	if saved := e.registry.FindCheckout(entry.RepoID, entry.Path); saved != nil && !saved.HasRepoMetadataSnapshot() {
		registry.StoreRepoMetadataStatus(saved, status)
	}
}

func (e *Engine) replaceRegistryEntry(entry registry.Entry) {
	e.registryMu.Lock()
	defer e.registryMu.Unlock()
	if e.registry == nil {
		e.registry = &registry.Registry{}
	}
	e.registry.Entries = replaceRegistryEntry(e.registry.Entries, entry)
}

func (e *Engine) setRegistryUpdatedAt(ts time.Time) {
	e.registryMu.Lock()
	defer e.registryMu.Unlock()
	if e.registry == nil {
		e.registry = &registry.Registry{}
	}
	e.registry.UpdatedAt = ts
}

func filterStatus(kind FilterKind, status model.RepoStatus, reg *registry.Registry) bool {
	switch kind {
	case FilterAll, "":
		// An empty kind is the conventional "no filter" and matches all repos.
		return true
	case FilterMissing:
		if reg == nil {
			return false
		}
		entry := findRegistryEntryForStatus(reg, status)
		return entry != nil && entry.Status == registry.StatusMissing
	case FilterDirty:
		return status.Worktree != nil && status.Worktree.Dirty
	case FilterClean:
		return status.Worktree != nil && !status.Worktree.Dirty
	case FilterGone:
		return status.Tracking.Status == model.TrackingGone
	case FilterDiverged:
		return status.Tracking.Status == model.TrackingDiverged
	case FilterBehind:
		return status.Tracking.Status == model.TrackingBehind
	case FilterAhead:
		return status.Tracking.Status == model.TrackingAhead
	case FilterEqual:
		return status.Tracking.Status == model.TrackingEqual
	case FilterRemoteMismatch:
		if reg == nil {
			return false
		}
		entry := findRegistryEntryForStatus(reg, status)
		if entry == nil {
			return false
		}
		return hasRemoteMismatch(status, *entry, nil)
	case FilterErrors:
		return status.Error != ""
	default:
		// Fail closed: an unknown filter must not match every repository.
		return false
	}
}

func findRegistryEntryForStatus(reg *registry.Registry, status model.RepoStatus) *registry.Entry {
	if reg == nil {
		return nil
	}
	return reg.FindEntry(status.RepoID, status.Path)
}

func hasRemoteMismatch(status model.RepoStatus, entry registry.Entry, normalizer vcs.URLNormalizer) bool {
	if normalizer == nil {
		normalizer = vcs.NewGitURLNormalizer()
	}
	regRemote := strings.TrimSpace(entry.RemoteURL)
	if regRemote == "" {
		return false
	}
	normalizedRegistry := normalizer.NormalizeURL(regRemote)
	if normalizedRegistry == "" {
		normalizedRegistry = regRemote
	}
	normalizedStatus := strings.TrimSpace(status.RepoID)
	if normalizedStatus == "" {
		return false
	}
	return normalizedRegistry != normalizedStatus
}

func sortRepoStatuses(statuses []model.RepoStatus) {
	sortutil.SortRepoStatuses(statuses)
}

func sortSyncResults(results []SyncResult) {
	// Sync is concurrent; explicit sort keeps output deterministic.
	sort.SliceStable(results, func(i, j int) bool {
		if results[i].RepoID == results[j].RepoID {
			return results[i].Action < results[j].Action
		}
		return results[i].RepoID < results[j].RepoID
	})
}

func replaceRegistryEntry(entries []registry.Entry, updated registry.Entry) []registry.Entry {
	for i := range entries {
		if entries[i].RepoID == updated.RepoID && entries[i].Path == updated.Path {
			entries[i] = updated
			return entries
		}
	}
	return entries
}

func findRegistryEntryForSyncResult(reg *registry.Registry, item SyncResult) *registry.Entry {
	if reg == nil {
		return nil
	}
	return reg.FindEntry(item.RepoID, item.Path)
}
