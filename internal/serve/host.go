package serve

import (
	stdctx "context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/go-github/v84/github"

	"github.com/vanducng/miu-cr/internal/cli/clierr"
	"github.com/vanducng/miu-cr/internal/config"
	mgithub "github.com/vanducng/miu-cr/internal/github"
	"github.com/vanducng/miu-cr/internal/store"
)

const maxHostClaimsPerTick = 32
const defaultHostJobLeaseDuration = 2 * time.Minute

// quietHeadDebounce is the short wait used when a longer debounce is configured
// and the head has no failed checks. A failed check keeps the full debounce.
const quietHeadDebounce = 2 * time.Minute
const hostJobHeartbeatInterval = 30 * time.Second
const hostFailedRetryBase = 5 * time.Minute
const hostFailedRetryCap = time.Hour

// hostNoRetryAt is past any retry window: the store requeues a failed job once available_at has passed, and an over-size request fails the same way every time.
var hostNoRetryAt = time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)

const defaultThreadResolutionSyncInterval = 5 * time.Minute

// Shared by the sync worker and RunHost drain so shutdown waits out an in-flight approval retry.
var threadResolutionSyncTimeout = 30 * time.Second

// Eight so one poll can sync more than the two already running.
const maxThreadResolutionSyncWorkers = 8

var runHostDrainGrace = 10 * time.Second
var hostPRFilterRegexCache sync.Map

var ErrHostRunnerStopTimeout = errors.New("host runner did not stop before drain deadline")

type HostTokenSource interface {
	Token(stdctx.Context) (string, error)
}

type HostRunnerConfig struct {
	Store           store.HostStore
	Repos           []HostRepoConfig
	TokenSources    map[string]HostTokenSource
	Reload          HostReloadFunc
	Source          pollSource
	Interval        time.Duration
	Dispatcher      Dispatcher
	Logger          *slog.Logger
	ReviewTO        time.Duration
	WorkerID        string
	NewNotifGetter  func(string) notifGetter
	NewGitHubClient func(string) mgithub.Client
	Prune           HostPruneConfig
	JanitorInterval time.Duration
	Now             func() time.Time
}

type HostReloadFunc func(stdctx.Context) (HostReload, error)

type HostReload struct {
	Repos           []HostRepoConfig
	TokenSources    map[string]HostTokenSource
	Interval        time.Duration
	ReviewTO        time.Duration
	Prune           HostPruneConfig
	JanitorInterval time.Duration
}

type HostThreadResolutionSync struct {
	Mode     string
	Interval time.Duration
}

func (c HostThreadResolutionSync) Enabled() bool {
	return c.Mode != "" && c.Mode != "off"
}

type HostRepoConfig struct {
	Name          string
	Owner         string
	Repo          string
	Slug          string
	GitURL        string
	DefaultBranch string
	GithubAccount string
	Enabled       bool
	Poll          bool
	ConfigHash    string
	PolicyHash    string
	PromptHash    string
	RulesHash     string
	ReviewTimeout time.Duration
	// Debounce delays enqueue-availability of a new head's review by this long, so a
	// burst of pushes coalesces (each newer head supersedes the prior queued job
	// before it becomes claimable). 0 = review immediately.
	Debounce             time.Duration
	ThreadResolutionSync HostThreadResolutionSync
	Review               JobReviewOptions
	PRFilter             config.HostPRFilter
}

type HostRunner struct {
	mu                sync.Mutex
	store             store.HostStore
	repos             []HostRepoConfig
	tokens            map[string]HostTokenSource
	reload            HostReloadFunc
	src               pollSource
	interval          time.Duration
	disp              Dispatcher
	log               *slog.Logger
	reviewTO          time.Duration
	workerID          string
	newGetter         func(string) notifGetter
	newGitHubClient   func(string) mgithub.Client
	prune             HostPruneConfig
	janitorInterval   time.Duration
	now               func() time.Time
	threadSyncLast    map[string]time.Time
	threadSyncActive  int
	threadSyncDone    chan struct{}
	threadSyncStop    bool
	threadSyncCancels []*threadSyncCancel
	activeJobs        map[prKey]activeHostJob
}

type hostRunnerSnapshot struct {
	repos           []HostRepoConfig
	tokens          map[string]HostTokenSource
	interval        time.Duration
	reviewTO        time.Duration
	prune           HostPruneConfig
	janitorInterval time.Duration
}

type activeHostJob struct {
	cancel    stdctx.CancelFunc
	ref       string
	jobID     int64
	attemptID int64
	attempt   int
	headSHA   string
}

type HostPruneConfig struct {
	ClosedSessionTTL     time.Duration
	CompletedJobTTL      time.Duration
	FinishedAttemptTTL   time.Duration
	InactiveWorkspaceTTL time.Duration
	PollCursorTTL        time.Duration
}

func NewHostRunner(cfg HostRunnerConfig) (*HostRunner, error) {
	if cfg.Store == nil {
		return nil, errors.New("host: store is required")
	}
	if cfg.Dispatcher == nil {
		return nil, errors.New("host: dispatcher is required")
	}
	if cfg.NewNotifGetter == nil {
		cfg.NewNotifGetter = NewNotifGetter
	}
	if cfg.NewGitHubClient == nil {
		cfg.NewGitHubClient = mgithub.NewClient
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.WorkerID == "" {
		cfg.WorkerID = fmt.Sprintf("host-%d", cfg.Now().UnixNano())
	}
	if cfg.Interval <= 0 {
		cfg.Interval = time.Minute
	}
	if cfg.Source == "" {
		cfg.Source = sourcePulls
	}
	if cfg.Source != sourcePulls {
		return nil, errors.New("host: only poll_source=pulls is supported in this milestone")
	}
	if err := validateHostRunnerRepos(cfg.Repos, cfg.TokenSources); err != nil {
		return nil, err
	}
	return &HostRunner{
		store:           cfg.Store,
		repos:           cfg.Repos,
		tokens:          cfg.TokenSources,
		reload:          cfg.Reload,
		src:             cfg.Source,
		interval:        cfg.Interval,
		disp:            cfg.Dispatcher,
		log:             cfg.Logger,
		reviewTO:        cfg.ReviewTO,
		workerID:        cfg.WorkerID,
		newGetter:       cfg.NewNotifGetter,
		newGitHubClient: cfg.NewGitHubClient,
		prune:           cfg.Prune,
		janitorInterval: cfg.JanitorInterval,
		now:             cfg.Now,
		threadSyncLast:  map[string]time.Time{},
		activeJobs:      map[prKey]activeHostJob{},
	}, nil
}

func validateHostRunnerRepos(repos []HostRepoConfig, tokens map[string]HostTokenSource) error {
	enabledRepos := 0
	for _, r := range repos {
		if !r.Enabled {
			continue
		}
		if tokens[r.GithubAccount] == nil {
			return fmt.Errorf("host: repo %s references unknown GitHub account %q", r.Slug, r.GithubAccount)
		}
		if r.Poll {
			enabledRepos++
		}
	}
	if enabledRepos == 0 {
		return errors.New("host: at least one enabled polling repo is required")
	}
	return nil
}

func (h *HostRunner) Reload(ctx stdctx.Context) error {
	next, err := h.loadReload(ctx)
	if err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.applyReloadLocked(next)
	return nil
}

func (h *HostRunner) loadReload(ctx stdctx.Context) (HostReload, error) {
	h.mu.Lock()
	reload := h.reload
	h.mu.Unlock()
	if reload == nil {
		return HostReload{}, nil
	}
	next, err := reload(ctx)
	if err != nil {
		return HostReload{}, err
	}
	if next.Repos == nil && next.TokenSources == nil {
		return next, nil
	}
	if err := validateHostRunnerRepos(next.Repos, next.TokenSources); err != nil {
		return HostReload{}, err
	}
	return next, nil
}

func (h *HostRunner) applyReloadLocked(next HostReload) {
	if next.Repos == nil && next.TokenSources == nil {
		return
	}
	h.repos = next.Repos
	h.tokens = next.TokenSources
	h.interval = next.Interval
	if h.interval <= 0 {
		h.interval = time.Minute
	}
	h.reviewTO = next.ReviewTO
	h.prune = next.Prune
	h.janitorInterval = next.JanitorInterval
}

func (h *HostRunner) snapshotLocked() hostRunnerSnapshot {
	return hostRunnerSnapshot{
		repos:           h.repos,
		tokens:          h.tokens,
		interval:        h.interval,
		reviewTO:        h.reviewTO,
		prune:           h.prune,
		janitorInterval: h.janitorInterval,
	}
}

func (h *HostRunner) snapshot() hostRunnerSnapshot {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.snapshotLocked()
}

func (h *HostRunner) Groups() map[string][]string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := map[string][]string{}
	for _, r := range h.repos {
		if !r.Enabled || !r.Poll {
			continue
		}
		out[r.GithubAccount] = append(out[r.GithubAccount], r.Slug)
	}
	return out
}

func (h *HostRunner) Run(ctx stdctx.Context) {
	nextJanitor := time.Time{}
	for {
		start := h.now()
		next, err := h.loadReload(ctx)
		if err != nil && ctx.Err() == nil {
			h.log.Warn("host: config reload failed; keeping previous config", "error", config.RedactString(err.Error()))
		}
		h.mu.Lock()
		oldJanitor := h.janitorInterval
		if err == nil {
			h.applyReloadLocked(next)
		}
		snap := h.snapshotLocked()
		h.mu.Unlock()
		if oldJanitor != snap.janitorInterval {
			nextJanitor = time.Time{}
		}
		if !snap.janitorIntervalIsOff() && !start.Before(nextJanitor) {
			if err := h.runJanitor(ctx, snap); err != nil && ctx.Err() == nil {
				h.log.Warn("host: janitor failed", "error", config.RedactString(err.Error()))
			}
			if ctx.Err() != nil {
				return
			}
			nextJanitor = start.Add(snap.janitorInterval)
		}
		pollFloor, err := h.tick(ctx, snap)
		if err != nil && ctx.Err() == nil {
			h.log.Warn("host: tick failed", "error", config.RedactString(err.Error()))
		}
		if ctx.Err() != nil {
			return
		}
		eff := snap.interval
		if pollFloor > eff {
			eff = pollFloor
		}
		wait := time.Until(start.Add(eff))
		if wait < 0 {
			wait = 0
		}
		if sleepCtx(ctx, wait) {
			return
		}
	}
}

func (h *HostRunner) RunJanitor(ctx stdctx.Context) error {
	return h.runJanitor(ctx, h.snapshot())
}

func (h *HostRunner) runJanitor(ctx stdctx.Context, snap hostRunnerSnapshot) error {
	p := snap.prune.policy(h.now().UTC())
	_, err := h.store.PruneHost(ctx, p)
	return err
}

func (s hostRunnerSnapshot) janitorIntervalIsOff() bool {
	return s.janitorInterval <= 0 || s.prune.isZero()
}

func (c HostPruneConfig) isZero() bool {
	return c.ClosedSessionTTL <= 0 &&
		c.CompletedJobTTL <= 0 &&
		c.FinishedAttemptTTL <= 0 &&
		c.InactiveWorkspaceTTL <= 0 &&
		c.PollCursorTTL <= 0
}

func (c HostPruneConfig) policy(now time.Time) store.HostPrunePolicy {
	var p store.HostPrunePolicy
	if c.ClosedSessionTTL > 0 {
		p.ClosedSessionsBefore = now.Add(-c.ClosedSessionTTL)
	}
	if c.CompletedJobTTL > 0 {
		p.CompletedJobsBefore = now.Add(-c.CompletedJobTTL)
	}
	if c.FinishedAttemptTTL > 0 {
		p.FinishedAttemptsBefore = now.Add(-c.FinishedAttemptTTL)
	}
	if c.InactiveWorkspaceTTL > 0 {
		p.InactiveWorkspacesBefore = now.Add(-c.InactiveWorkspaceTTL)
	}
	if c.PollCursorTTL > 0 {
		p.PollCursorsBefore = now.Add(-c.PollCursorTTL)
	}
	return p
}

func (h *HostRunner) Tick(ctx stdctx.Context) error {
	next, err := h.loadReload(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return err
		}
		h.log.Warn("host: config reload failed; keeping previous config", "error", config.RedactString(err.Error()))
	}
	h.mu.Lock()
	if err == nil {
		h.applyReloadLocked(next)
	}
	snap := h.snapshotLocked()
	h.mu.Unlock()
	_, err = h.tick(ctx, snap)
	return err
}

func (h *HostRunner) tick(ctx stdctx.Context, snap hostRunnerSnapshot) (time.Duration, error) {
	reposByID, reposBySlug, err := h.reconcileRepos(ctx, snap.repos)
	if err != nil {
		return 0, err
	}
	var pollFloor time.Duration
	for _, repo := range snap.repos {
		if !repo.Enabled || !repo.Poll {
			continue
		}
		rec, ok := reposBySlug[repo.Slug]
		if !ok {
			continue
		}
		wait, err := h.pollRepo(ctx, snap, repo, rec.ID)
		if wait > pollFloor {
			pollFloor = wait
		}
		if err != nil {
			h.log.Warn("host: repo poll failed", "repo", repo.Slug, "error", config.RedactString(err.Error()))
		}
	}
	return pollFloor, h.claimReady(ctx, snap, reposByID)
}

func (h *HostRunner) reconcileRepos(ctx stdctx.Context, repos []HostRepoConfig) (map[int64]HostRepoConfig, map[string]store.HostRepo, error) {
	byID := map[int64]HostRepoConfig{}
	bySlug := map[string]store.HostRepo{}
	for _, r := range repos {
		if !r.Enabled {
			continue
		}
		rec, err := h.store.ReconcileHostRepo(ctx, store.HostRepoInput{
			Name:          r.Name,
			Owner:         r.Owner,
			Repo:          r.Repo,
			Slug:          r.Slug,
			GitURL:        r.GitURL,
			DefaultBranch: r.DefaultBranch,
			GithubAccount: r.GithubAccount,
			Enabled:       r.Enabled,
			Poll:          r.Poll,
			ConfigHash:    r.ConfigHash,
		})
		if err != nil {
			return nil, nil, err
		}
		byID[rec.ID] = r
		bySlug[r.Slug] = rec
	}
	return byID, bySlug, nil
}

func (h *HostRunner) registerActiveHostJob(key prKey, ref string, jobID, attemptID int64, attempt int, headSHA string) (stdctx.Context, func()) {
	ctx, cancel := stdctx.WithCancel(stdctx.Background())
	h.mu.Lock()
	h.activeJobs[key] = activeHostJob{cancel: cancel, ref: ref, jobID: jobID, attemptID: attemptID, attempt: attempt, headSHA: headSHA}
	h.mu.Unlock()
	var once sync.Once
	cleanup := func() {
		once.Do(func() {
			h.mu.Lock()
			if active, ok := h.activeJobs[key]; ok && active.jobID == jobID && active.attemptID == attemptID {
				delete(h.activeJobs, key)
			}
			h.mu.Unlock()
			cancel()
		})
	}
	return ctx, cleanup
}

func (h *HostRunner) cancelClosedActiveHostJobs(repo HostRepoConfig, openNumbers []int64) int {
	open := make(map[int]struct{}, len(openNumbers))
	for _, number := range openNumbers {
		if number > 0 && number <= int64(math.MaxInt) {
			open[int(number)] = struct{}{}
		}
	}
	var canceled []activeHostJob
	h.mu.Lock()
	for key, active := range h.activeJobs {
		if key.Owner != repo.Owner || key.Repo != repo.Repo {
			continue
		}
		if _, ok := open[key.Number]; ok {
			continue
		}
		delete(h.activeJobs, key)
		canceled = append(canceled, active)
	}
	h.mu.Unlock()
	for _, active := range canceled {
		active.cancel()
		h.log.Info("review lifecycle", "phase", "suppressed", "ref", active.ref, "job_id", active.jobID, "attempt_id", active.attemptID, "attempt", active.attempt, "head_sha", ShortSHA(active.headSHA), "reason", "closed_pr")
	}
	return len(canceled)
}

func (h *HostRunner) cancelSupersededActiveHostJobs(repo HostRepoConfig, latestHeads map[int]string) int {
	type canceledJob struct {
		active        activeHostJob
		latestHeadSHA string
	}
	var canceled []canceledJob
	h.mu.Lock()
	for key, active := range h.activeJobs {
		if key.Owner != repo.Owner || key.Repo != repo.Repo {
			continue
		}
		latestHead, ok := latestHeads[key.Number]
		if !ok || active.headSHA == latestHead {
			continue
		}
		delete(h.activeJobs, key)
		canceled = append(canceled, canceledJob{active: active, latestHeadSHA: latestHead})
	}
	h.mu.Unlock()
	for _, item := range canceled {
		item.active.cancel()
		h.log.Info("review lifecycle", "phase", "suppressed", "ref", item.active.ref, "job_id", item.active.jobID, "attempt_id", item.active.attemptID, "attempt", item.active.attempt, "head_sha", ShortSHA(item.active.headSHA), "latest_head_sha", ShortSHA(item.latestHeadSHA), "reason", "superseded_head")
	}
	return len(canceled)
}

func (h *HostRunner) pollRepo(ctx stdctx.Context, snap hostRunnerSnapshot, repo HostRepoConfig, repoID int64) (time.Duration, error) {
	token, err := snap.tokens[repo.GithubAccount].Token(ctx)
	if err != nil {
		return 0, err
	}
	getter := h.newGetter(token)
	prs, pollFloor, err := h.listOpenPRs(ctx, getter, repo)
	if err != nil {
		return pollFloor, err
	}
	var ghClient mgithub.Client
	getGitHubClient := func() mgithub.Client {
		if ghClient == nil {
			ghClient = h.newGitHubClient(token)
		}
		return ghClient
	}
	var botLogin string
	var loginOnce sync.Once
	lookupLogin := func() string {
		loginOnce.Do(func() {
			botLogin, _ = getGitHubClient().CurrentLogin(ctx)
		})
		return botLogin
	}
	now := h.now().UTC()
	if err := h.store.UpsertHostPollCursor(ctx, store.HostPollCursorInput{RepoID: repoID, Source: string(sourcePulls), Cursor: now.Format(time.RFC3339Nano), LastPolledAt: now}); err != nil {
		return pollFloor, err
	}
	openNumbers := make([]int64, 0, len(prs))
	openHeads := make([]store.HostPRHead, 0, len(prs))
	latestHeads := make(map[int]string, len(prs))
	for _, pr := range prs {
		number := int64(pr.GetNumber())
		head := pr.GetHead().GetSHA()
		if number <= 0 {
			continue
		}
		if decision := hostPRFilterAllows(repo.PRFilter, pr); !decision.Allowed {
			h.log.Debug("host: PR ignored by filter", hostPRFilterLogAttrs(repo, pr, decision)...)
			continue
		}
		h.scanRepliesOnPoll(ctx, getGitHubClient(), repo, pr, token, lookupLogin())
		if head == "" {
			openNumbers = append(openNumbers, number)
			continue
		}
		openNumbers = append(openNumbers, number)
		openHeads = append(openHeads, store.HostPRHead{Number: number, HeadSHA: head})
		if number <= int64(math.MaxInt) {
			latestHeads[int(number)] = head
		}
		session, err := h.store.UpsertHostPRSession(ctx, store.HostPRSessionInput{
			RepoID:  repoID,
			Number:  number,
			State:   "open",
			HeadSHA: head,
			BaseSHA: pr.GetBase().GetSHA(),
			Branch:  pr.GetHead().GetRef(),
			Title:   pr.GetTitle(),
		})
		if err != nil {
			h.log.Warn("host: failed to upsert PR session", "repo", repo.Slug, "pr", number, "error", config.RedactString(err.Error()))
			continue
		}
		delay := reviewDebounce(repo.Debounce, headChecksFailing(ctx, h, getGitHubClient(), repo, head))
		job, queued, err := h.store.EnqueueHostJob(ctx, store.HostJobInput{
			RepoID:     repoID,
			SessionID:  session.ID,
			Number:     number,
			HeadSHA:    head,
			BaseSHA:    pr.GetBase().GetSHA(),
			PolicyHash: repo.PolicyHash,
			PromptHash: repo.PromptHash,
			RulesHash:  repo.RulesHash,
			// Debounce: not claimable until the head has been stable this long. ON
			// CONFLICT the first enqueue wins, except a later poll may move a queued
			// job earlier. A newer head supersedes this job before it is claimable.
			// 0 => now (review immediately).
			AvailableAt: now.Add(delay),
			Now:         now,
		})
		if err != nil {
			h.log.Warn("host: failed to enqueue PR review", "repo", repo.Slug, "pr", number, "error", config.RedactString(err.Error()))
			continue
		}
		if queued && delay > 0 && job.AvailableAt.After(now) {
			h.updateQueuedSummaryStatus(ctx, getGitHubClient(), repo, pr, job.AvailableAt, delay)
		}
		if repo.ThreadResolutionSync.Enabled() || deferredApprovalEnabled(repo.Review.Approval) {
			h.enqueueThreadResolutionSync(ctx, getGitHubClient(), repo, pr, now)
		}
	}
	superseded, supersededErr := h.store.ReconcileHostSupersededPRHeads(ctx, store.HostSupersededPRHeadsInput{RepoID: repoID, Heads: openHeads, Now: now})
	supersededActiveCanceled := h.cancelSupersededActiveHostJobs(repo, latestHeads)
	if supersededErr != nil {
		h.log.Warn("host: failed to reconcile superseded PR heads", "repo", repo.Slug, "active_canceled", supersededActiveCanceled, "error", config.RedactString(supersededErr.Error()))
	} else if superseded.JobsCanceled > 0 || supersededActiveCanceled > 0 {
		h.log.Info("host: reconciled superseded PR heads", "repo", repo.Slug, "jobs_canceled", superseded.JobsCanceled, "active_canceled", supersededActiveCanceled)
	}
	res, err := h.store.ReconcileHostClosedPRs(ctx, store.HostClosedPRsInput{RepoID: repoID, OpenNumbers: openNumbers, Now: now})
	activeCanceled := h.cancelClosedActiveHostJobs(repo, openNumbers)
	if err != nil {
		h.log.Warn("host: failed to reconcile closed PRs", "repo", repo.Slug, "active_canceled", activeCanceled, "error", config.RedactString(err.Error()))
	} else if res.SessionsClosed > 0 || res.JobsCanceled > 0 || activeCanceled > 0 {
		h.log.Info("host: reconciled closed PRs", "repo", repo.Slug, "sessions_closed", res.SessionsClosed, "jobs_canceled", res.JobsCanceled, "active_canceled", activeCanceled)
	}
	h.pruneThreadResolutionSync(repo.Slug, openNumbers)
	return pollFloor, nil
}

func reviewDebounce(configured time.Duration, checksFailing bool) time.Duration {
	if checksFailing || configured <= quietHeadDebounce {
		return configured
	}
	return quietHeadDebounce
}

func headChecksFailing(ctx stdctx.Context, h *HostRunner, client mgithub.Client, repo HostRepoConfig, head string) bool {
	if repo.Debounce <= quietHeadDebounce || client == nil || head == "" {
		return false
	}
	failing, err := mgithub.HeadChecksFailing(ctx, client, repo.Owner, repo.Repo, head)
	if err != nil {
		h.log.Warn("host: check status unavailable, keeping full debounce",
			"repo", repo.Slug, "head_sha", ShortSHA(head), "reason", "checks_unverified",
			"error", config.RedactString(err.Error()))
		return true
	}
	return failing
}

func (h *HostRunner) updateQueuedSummaryStatus(ctx stdctx.Context, client mgithub.Client, repo HostRepoConfig, pr *github.PullRequest, availableAt time.Time, debounce time.Duration) {
	info := hostPRInfo(repo, pr)
	key := fmt.Sprintf("%s/%s#%d", info.Owner, info.Repo, info.Number)
	var action mgithub.UpsertAction
	var url string
	var err error
	ran, _ := TryWithPRFlight(key, func() error {
		action, url, err = mgithub.UpsertSummaryStatus(ctx, client, info, mgithub.RenderQueuedSummaryStatus(info, availableAt, debounce), mgithub.RenderQueuedSummary(info, availableAt, debounce, ""))
		return nil
	})
	if !ran {
		h.log.Debug("host: queued summary status skipped",
			"repo", repo.Slug, "pr", info.Number, "head_sha", ShortSHA(info.HeadSHA),
			"reason", "pr_flight_busy")
		return
	}
	if err != nil {
		h.log.Warn("host: failed to update queued summary status",
			"repo", repo.Slug, "pr", info.Number, "head_sha", ShortSHA(info.HeadSHA),
			"available_at", availableAt.Format(time.RFC3339), "debounce", debounce.String(),
			"error", config.RedactString(err.Error()))
		return
	}
	h.log.Info("host: queued summary status updated",
		"repo", repo.Slug, "pr", info.Number, "head_sha", ShortSHA(info.HeadSHA),
		"available_at", availableAt.Format(time.RFC3339), "debounce", debounce.String(),
		"summary_action", string(action), "summary_url", url)
}

func hostPRInfo(repo HostRepoConfig, pr *github.PullRequest) *mgithub.PRInfo {
	owner, name := repo.Owner, repo.Repo
	if (owner == "" || name == "") && strings.Contains(repo.Slug, "/") {
		parts := strings.SplitN(repo.Slug, "/", 2)
		if owner == "" {
			owner = parts[0]
		}
		if name == "" {
			name = parts[1]
		}
	}
	head := pr.GetHead().GetRepo()
	isFork := head == nil ||
		!strings.EqualFold(head.GetOwner().GetLogin(), owner) ||
		!strings.EqualFold(head.GetName(), name)
	htmlBase := pr.GetBase().GetRepo().GetHTMLURL()
	if htmlBase == "" && repo.Slug != "" {
		htmlBase = "https://github.com/" + repo.Slug
	}
	return &mgithub.PRInfo{
		Owner:             owner,
		Repo:              name,
		Number:            pr.GetNumber(),
		HeadSHA:           pr.GetHead().GetSHA(),
		BaseSHA:           pr.GetBase().GetSHA(),
		BaseBranch:        pr.GetBase().GetRef(),
		HTMLBase:          htmlBase,
		ChangedFiles:      pr.GetChangedFiles(),
		Additions:         int64(pr.GetAdditions()),
		Deletions:         int64(pr.GetDeletions()),
		AuthorLogin:       pr.GetUser().GetLogin(),
		AuthorAssociation: pr.GetAuthorAssociation(),
		IsFork:            isFork,
	}
}

func (h *HostRunner) reserveThreadResolutionSync(slug string, number int64, interval time.Duration, now time.Time) (bool, string) {
	if interval <= 0 {
		interval = defaultThreadResolutionSyncInterval
	}
	key := fmt.Sprintf("%s#%d", slug, number)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.threadSyncStop {
		delete(h.threadSyncLast, key)
		return false, "stopping"
	}
	if last, ok := h.threadSyncLast[key]; ok && now.Sub(last) < interval {
		return false, "throttled"
	}
	if h.threadSyncActive >= maxThreadResolutionSyncWorkers {
		delete(h.threadSyncLast, key)
		return false, "workers_busy"
	}
	h.threadSyncLast[key] = now
	if h.threadSyncActive == 0 {
		h.threadSyncDone = make(chan struct{})
	}
	h.threadSyncActive++
	return true, ""
}

func (h *HostRunner) pruneThreadResolutionSync(slug string, openNumbers []int64) {
	open := make(map[int64]struct{}, len(openNumbers))
	for _, number := range openNumbers {
		open[number] = struct{}{}
	}
	prefix := slug + "#"
	h.mu.Lock()
	defer h.mu.Unlock()
	for key := range h.threadSyncLast {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		number, err := strconv.ParseInt(strings.TrimPrefix(key, prefix), 10, 64)
		if err != nil {
			delete(h.threadSyncLast, key)
			continue
		}
		if _, ok := open[number]; !ok {
			delete(h.threadSyncLast, key)
		}
	}
}

func (h *HostRunner) enqueueThreadResolutionSync(ctx stdctx.Context, client mgithub.Client, repo HostRepoConfig, pr *github.PullRequest, now time.Time) {
	info := hostPRInfo(repo, pr)
	ok, reason := h.reserveThreadResolutionSync(repo.Slug, int64(info.Number), repo.ThreadResolutionSync.Interval, now)
	if !ok {
		if reason == "stopping" {
			h.log.Warn("host: conversation resolution sync dropped; host stopping", "repo", repo.Slug, "pr", info.Number, "head_sha", info.HeadSHA)
		}
		if reason == "workers_busy" {
			h.log.Warn("host: conversation resolution sync dropped; workers busy", "repo", repo.Slug, "pr", info.Number, "head_sha", info.HeadSHA)
		}
		return
	}
	syncCtx, cancel := stdctx.WithTimeout(stdctx.WithoutCancel(ctx), threadResolutionSyncTimeout)
	tracked := h.trackSyncCancel(cancel)
	go func() {
		defer h.finishThreadResolutionSync()
		defer h.untrackSyncCancel(tracked)
		defer cancel()
		h.syncThreadResolution(syncCtx, client, repo, info, now)
	}()
}

type threadSyncCancel struct {
	fn stdctx.CancelFunc
}

func (h *HostRunner) trackSyncCancel(fn stdctx.CancelFunc) *threadSyncCancel {
	item := &threadSyncCancel{fn: fn}
	h.mu.Lock()
	h.threadSyncCancels = append(h.threadSyncCancels, item)
	h.mu.Unlock()
	return item
}

func (h *HostRunner) untrackSyncCancel(item *threadSyncCancel) {
	h.mu.Lock()
	defer h.mu.Unlock()
	kept := h.threadSyncCancels[:0]
	for _, c := range h.threadSyncCancels {
		if c != item {
			kept = append(kept, c)
		}
	}
	h.threadSyncCancels = kept
}

func (h *HostRunner) cancelThreadSyncs() {
	h.mu.Lock()
	items := append([]*threadSyncCancel(nil), h.threadSyncCancels...)
	h.mu.Unlock()
	for _, item := range items {
		item.fn()
	}
}

func (h *HostRunner) finishThreadResolutionSync() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.threadSyncActive <= 0 {
		return
	}
	h.threadSyncActive--
	if h.threadSyncActive == 0 && h.threadSyncDone != nil {
		close(h.threadSyncDone)
		h.threadSyncDone = nil
	}
}

func deferredApprovalEnabled(policy config.ApprovalPolicy) bool {
	return policy.Mode == "clean" || policy.Mode == "threshold"
}

func (h *HostRunner) syncThreadResolution(ctx stdctx.Context, client mgithub.Client, repo HostRepoConfig, info *mgithub.PRInfo, now time.Time) {
	key := fmt.Sprintf("%s/%s#%d", info.Owner, info.Repo, info.Number)
	_ = WithPRFlight(key, func() error {
		if repo.ThreadResolutionSync.Enabled() {
			h.syncConversationResolution(ctx, client, repo, info, now)
		}
		if deferredApprovalEnabled(repo.Review.Approval) {
			h.retryDeferredApproval(ctx, client, repo, info)
		}
		return nil
	})
}

func (h *HostRunner) retryDeferredApproval(ctx stdctx.Context, client mgithub.Client, repo HostRepoConfig, info *mgithub.PRInfo) {
	res, err := mgithub.RetryDeferredApproval(ctx, client, info, repo.Review.Approval)
	attrs := []any{"repo", repo.Slug, "pr", info.Number, "head_sha", ShortSHA(info.HeadSHA), "reason", res.Reason}
	if res.Approved {
		attrs = append(attrs, "approved", true)
	}
	if res.Cleared {
		attrs = append(attrs, "cleared", true)
	}
	if err != nil || mgithub.DeferredApprovalNeedsAttention(res.Reason) {
		if err != nil {
			attrs = append(attrs, "error", config.RedactString(err.Error()))
		}
		h.log.Warn("host: deferred approval retry failed", attrs...)
		return
	}
	if res.Approved || res.Cleared {
		h.log.Info("host: deferred approval retry finished", attrs...)
		return
	}
	h.log.Debug("host: deferred approval retry skipped", attrs...)
}

func (h *HostRunner) scanRepliesOnPoll(ctx stdctx.Context, client mgithub.Client, repo HostRepoConfig, pr *github.PullRequest, token, botLogin string) {
	if pr == nil || pr.GetNumber() <= 0 {
		return
	}
	h.log.Debug("host: scanning thread replies",
		"repo", repo.Slug, "pr", pr.GetNumber(), "reason", "poll")
	h.scanThreadReplies(ctx, client, repo, hostPRInfo(repo, pr), token, botLogin)
}

func (h *HostRunner) scanThreadReplies(ctx stdctx.Context, client mgithub.Client, repo HostRepoConfig, info *mgithub.PRInfo, token, botLogin string) {
	if h.disp == nil || client == nil || info == nil || strings.TrimSpace(token) == "" {
		return
	}
	replies, err := mgithub.ListActionableReplies(ctx, client, info, botLogin)
	if err != nil {
		h.log.Warn("host: thread reply scan failed",
			"repo", repo.Slug, "pr", info.Number, "head_sha", ShortSHA(info.HeadSHA),
			"reason", "list_failed", "error", config.RedactString(err.Error()))
		return
	}
	timeout := repo.ReviewTimeout
	if timeout <= 0 {
		timeout = 15 * time.Minute
	}
	ref := fmt.Sprintf("%s/%s#%d", info.Owner, info.Repo, info.Number)
	now := time.Now()
	if h.now != nil {
		now = h.now()
	}
	for _, reply := range replies {
		if !ReplyRetryReady(ReplyRetryKey(ref, reply.CommentID), now) {
			h.log.Debug("host: thread reply cooling down",
				"repo", repo.Slug, "pr", info.Number, "head_sha", ShortSHA(info.HeadSHA),
				"comment_id", reply.CommentID, "reason", "retry_deferred")
			continue
		}
		opts := repo.Review
		body := reply
		job := Job{
			Key:            prKey{Owner: info.Owner, Repo: info.Repo, Number: info.Number, CommentID: reply.CommentID},
			Ref:            ref,
			Token:          token,
			Timeout:        timeout,
			StalledTimeout: opts.StalledTimeout,
			Review:         &opts,
			HeadSHA:        info.HeadSHA,
			Kind:           JobKindThreadReply,
			Reply: &ThreadReply{
				CommentID:         body.CommentID,
				Body:              body.Body,
				UserLogin:         body.UserLogin,
				AuthorAssociation: body.AuthorAssociation,
				InReplyTo:         body.InReplyTo,
				Kind:              body.Kind,
				HostRetry:         true,
			},
		}
		result := h.disp.Submit(job)
		reason, warn, skip := replyDispatchSkip(result)
		if skip {
			attrs := []any{
				"repo", repo.Slug, "pr", info.Number, "head_sha", ShortSHA(info.HeadSHA),
				"comment_id", reply.CommentID, "reason", reason, "submit", result.String(),
			}
			if warn {
				h.log.Warn("host: thread reply not queued", attrs...)
			} else {
				h.log.Debug("host: thread reply not queued", attrs...)
			}
			continue
		}
		h.log.Info("host: thread reply queued",
			"repo", repo.Slug, "pr", info.Number, "head_sha", ShortSHA(info.HeadSHA),
			"comment_id", reply.CommentID)
	}
}

// replyDispatchSkip reports why a thread reply was not queued. Already in flight is not a drop.
func replyDispatchSkip(result SubmitResult) (reason string, warn, skip bool) {
	switch result {
	case SubmitQueued:
		return "", false, false
	case SubmitCoalesced, SubmitDuplicate:
		return "already_inflight", false, true
	case SubmitFull:
		return "queue_full", true, true
	case SubmitClosed:
		return "dispatcher_closed", true, true
	default:
		return "dispatch_rejected", true, true
	}
}

func (h *HostRunner) syncConversationResolution(ctx stdctx.Context, client mgithub.Client, repo HostRepoConfig, info *mgithub.PRInfo, now time.Time) {
	res, err := mgithub.SyncSummaryConversationResolved(ctx, client, info, repo.Review.Approval, now)
	attrs := []any{"repo", repo.Slug, "pr", info.Number, "head_sha", info.HeadSHA, "reason", res.Reason, "resolved", res.Resolved, "reopened", res.Reopened, "entries", res.Entries}
	if res.Approved {
		attrs = append(attrs, "approved", true)
	} else if res.ApproveReason != "" {
		attrs = append(attrs, "approve_skipped", res.ApproveReason)
	}
	if err != nil {
		attrs = append(attrs, "error", config.RedactString(err.Error()))
		h.log.Warn("host: conversation resolution sync failed", attrs...)
		return
	}
	if res.Action == mgithub.UpsertEdited {
		h.log.Info("host: conversation resolution sync updated summary", attrs...)
		return
	}
	h.log.Debug("host: conversation resolution sync skipped", attrs...)
}

func hostPRFilterLogAttrs(repo HostRepoConfig, pr *github.PullRequest, decision hostPRFilterDecision) []any {
	attrs := []any{
		"repo", repo.Slug,
		"pr", pr.GetNumber(),
		"title", pr.GetTitle(),
		"draft", pr.GetDraft(),
		"author", pr.GetUser().GetLogin(),
		"author_type", pr.GetUser().GetType(),
		"author_association", pr.GetAuthorAssociation(),
		"base_branch", pr.GetBase().GetRef(),
		"head_branch", pr.GetHead().GetRef(),
		"base_sha", pr.GetBase().GetSHA(),
		"head_sha", pr.GetHead().GetSHA(),
		"labels", githubLabelNames(pr.Labels),
		"requested_reviewers", githubUserLogins(pr.RequestedReviewers),
	}
	attrs = append(attrs, decision.logAttrs()...)
	return attrs
}

type hostPRFilterDecision struct {
	Allowed    bool
	Reason     string
	ReasonCode string
	RuleIndex  int
	RuleAction string
	Rule       config.HostPRFilterRule
}

func (d hostPRFilterDecision) logAttrs() []any {
	attrs := []any{"reason", d.Reason, "reason_code", d.ReasonCode}
	if d.RuleIndex >= 0 {
		attrs = append(attrs, "rule_index", d.RuleIndex, "rule_action", d.RuleAction)
		attrs = appendHostPRFilterRuleAttrs(attrs, d.Rule)
	}
	return attrs
}

func appendHostPRFilterRuleAttrs(attrs []any, rule config.HostPRFilterRule) []any {
	for _, field := range hostPRFilterRuleFields(rule) {
		if len(field.values) > 0 {
			attrs = append(attrs, field.attrKey, field.values)
		}
	}
	return attrs
}

func hostPRFilterAllows(filter config.HostPRFilter, pr *github.PullRequest) hostPRFilterDecision {
	if pr.GetDraft() && (filter.IncludeDrafts == nil || !*filter.IncludeDrafts) {
		return hostPRFilterDecision{Allowed: false, Reason: "draft PR and include_drafts=false", ReasonCode: "draft", RuleIndex: -1}
	}
	allow := filter.DefaultAction != "exclude"
	decision := hostPRFilterDecision{Allowed: allow, Reason: "default_action=exclude", ReasonCode: "default_action_exclude", RuleIndex: -1}
	for i, rule := range filter.Rules {
		if hostPRFilterRuleMatches(rule, pr) {
			allow = rule.Action == "include"
			decision = hostPRFilterDecision{
				Allowed:    allow,
				Reason:     hostPRFilterRuleReason(i, rule),
				ReasonCode: "rule_" + rule.Action,
				RuleIndex:  i,
				RuleAction: rule.Action,
				Rule:       rule,
			}
		}
	}
	if allow {
		return hostPRFilterDecision{Allowed: true, RuleIndex: -1}
	}
	return decision
}

func hostPRFilterRuleMatches(rule config.HostPRFilterRule, pr *github.PullRequest) bool {
	return anyEqualFold(rule.Authors, pr.GetUser().GetLogin()) &&
		anyEqualFold(rule.AuthorTypes, pr.GetUser().GetType()) &&
		anyEqualFold(rule.AuthorAssociations, pr.GetAuthorAssociation()) &&
		anyRegexp(rule.TitleRegexes, pr.GetTitle()) &&
		anyLabel(rule.Labels, pr.Labels) &&
		anyUser(rule.RequestedReviewers, pr.RequestedReviewers) &&
		anyEqualFold(rule.BaseBranches, pr.GetBase().GetRef()) &&
		anyEqualFold(rule.HeadBranches, pr.GetHead().GetRef())
}

func hostPRFilterRuleReason(i int, rule config.HostPRFilterRule) string {
	parts := []string{fmt.Sprintf("rule[%d].%s", i, rule.Action)}
	for _, field := range hostPRFilterRuleFields(rule) {
		if len(field.values) > 0 {
			parts = append(parts, field.reasonKey+"="+strings.Join(field.values, ","))
		}
	}
	return strings.Join(parts, " ")
}

type hostPRFilterRuleField struct {
	reasonKey string
	attrKey   string
	values    []string
}

func hostPRFilterRuleFields(rule config.HostPRFilterRule) []hostPRFilterRuleField {
	return []hostPRFilterRuleField{
		{"authors", "rule_authors", rule.Authors},
		{"author_types", "rule_author_types", rule.AuthorTypes},
		{"author_associations", "rule_author_associations", rule.AuthorAssociations},
		{"title_regexes", "rule_title_regexes", rule.TitleRegexes},
		{"labels", "rule_labels", rule.Labels},
		{"requested_reviewers", "rule_requested_reviewers", rule.RequestedReviewers},
		{"base_branches", "rule_base_branches", rule.BaseBranches},
		{"head_branches", "rule_head_branches", rule.HeadBranches},
	}
}

func anyEqualFold(wants []string, got string) bool {
	if len(wants) == 0 {
		return true
	}
	for _, want := range wants {
		if strings.EqualFold(want, got) {
			return true
		}
	}
	return false
}

func anyRegexp(patterns []string, got string) bool {
	if len(patterns) == 0 {
		return true
	}
	for _, pattern := range patterns {
		re, err := cachedHostPRFilterRegex(pattern)
		if err != nil {
			continue
		}
		if re.MatchString(got) {
			return true
		}
	}
	return false
}

func cachedHostPRFilterRegex(pattern string) (*regexp.Regexp, error) {
	if cached, ok := hostPRFilterRegexCache.Load(pattern); ok {
		return cached.(*regexp.Regexp), nil
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, err
	}
	actual, _ := hostPRFilterRegexCache.LoadOrStore(pattern, re)
	return actual.(*regexp.Regexp), nil
}

func anyLabel(wants []string, labels []*github.Label) bool {
	if len(wants) == 0 {
		return true
	}
	for _, label := range labels {
		for _, want := range wants {
			if strings.EqualFold(want, label.GetName()) {
				return true
			}
		}
	}
	return false
}

func githubLabelNames(labels []*github.Label) []string {
	out := make([]string, 0, len(labels))
	for _, label := range labels {
		if name := label.GetName(); name != "" {
			out = append(out, name)
		}
	}
	return out
}

func anyUser(wants []string, users []*github.User) bool {
	if len(wants) == 0 {
		return true
	}
	for _, user := range users {
		for _, want := range wants {
			if strings.EqualFold(want, user.GetLogin()) {
				return true
			}
		}
	}
	return false
}

func githubUserLogins(users []*github.User) []string {
	out := make([]string, 0, len(users))
	for _, user := range users {
		if login := user.GetLogin(); login != "" {
			out = append(out, login)
		}
	}
	return out
}

func (h *HostRunner) listOpenPRs(ctx stdctx.Context, getter notifGetter, repo HostRepoConfig) ([]*github.PullRequest, time.Duration, error) {
	opts := &github.PullRequestListOptions{State: "open", ListOptions: github.ListOptions{PerPage: 100}}
	var out []*github.PullRequest
	var pollFloor time.Duration
	for {
		prs, resp, err := getter.ListOpenPRs(ctx, repo.Owner, repo.Repo, opts)
		if wait := pollIntervalOf(resp); wait > pollFloor {
			pollFloor = wait
		}
		if err != nil {
			return nil, pollFloor, err
		}
		out = append(out, prs...)
		if resp == nil || resp.NextPage == 0 {
			return out, pollFloor, nil
		}
		opts.Page = resp.NextPage
	}
}

func (h *HostRunner) claimReady(ctx stdctx.Context, snap hostRunnerSnapshot, repos map[int64]HostRepoConfig) error {
	for claims := 0; claims < maxHostClaimsPerTick; claims++ {
		claimLease := hostJobLeaseDuration(snap.reviewTO)
		claim, ok, err := h.store.ClaimHostJob(ctx, store.HostJobClaimInput{WorkerID: h.workerID, Now: h.now().UTC(), LeaseDuration: claimLease})
		if err != nil || !ok {
			return err
		}
		repo, ok := repos[claim.Job.RepoID]
		if !ok {
			_ = h.store.CompleteHostJob(ctx, store.HostJobCompleteInput{JobID: claim.Job.ID, AttemptID: claim.AttemptID, Status: "failed", Error: "repo config not loaded", Now: h.now().UTC()})
			continue
		}
		token, err := snap.tokens[repo.GithubAccount].Token(ctx)
		if err != nil {
			now := h.now().UTC()
			_ = h.store.CompleteHostJob(ctx, store.HostJobCompleteInput{JobID: claim.Job.ID, AttemptID: claim.AttemptID, Status: "failed", Error: config.RedactString(err.Error()), Now: now, AvailableAt: now.Add(hostFailedRetryDelay(claim.Job.Attempts))})
			continue
		}
		review := repo.Review
		timeout := repo.ReviewTimeout
		if timeout <= 0 {
			timeout = snap.reviewTO
		}
		if claim.Job.Number <= 0 || claim.Job.Number > int64(math.MaxInt) {
			_ = h.store.CompleteHostJob(ctx, store.HostJobCompleteInput{JobID: claim.Job.ID, AttemptID: claim.AttemptID, Status: "failed", Error: "invalid PR number", Now: h.now().UTC()})
			continue
		}
		jobID, attemptID, attempts := claim.Job.ID, claim.AttemptID, claim.Job.Attempts
		ref := fmt.Sprintf("%s/%s#%d", repo.Owner, repo.Repo, claim.Job.Number)
		jobKey := prKey{Owner: repo.Owner, Repo: repo.Repo, Number: int(claim.Job.Number)}
		jobCtx, cleanupActive := h.registerActiveHostJob(jobKey, ref, jobID, attemptID, attempts, claim.Job.HeadSHA)
		heartbeatLease := hostJobLeaseDuration(timeout)
		stopHeartbeat := h.startHostJobHeartbeat(ctx, jobID, attemptID, attempts, claim.Job.HeadSHA, heartbeatLease, ref)
		jobStart := h.now()
		job := Job{
			Context:        jobCtx,
			Key:            jobKey,
			Ref:            ref,
			Token:          token,
			Timeout:        timeout,
			StalledTimeout: review.StalledTimeout,
			Review:         &review,
			HeadSHA:        claim.Job.HeadSHA,
			Title:          claim.Title,
			HostJobID:      jobID,
			HostAttemptID:  attemptID,
			HostAttempt:    attempts,
			OnDone: func(runErr error) {
				cleanupActive()
				stopHeartbeat()
				status := "done"
				msg := ""
				if runErr != nil {
					msg = config.RedactString(runErr.Error())
					if errors.Is(runErr, stdctx.Canceled) {
						status = "canceled"
					} else {
						status = "failed"
					}
				}
				cctx, cancel := stdctx.WithTimeout(stdctx.WithoutCancel(ctx), 10*time.Second)
				defer cancel()
				now := h.now().UTC()
				availableAt := now
				if status == "failed" {
					availableAt = now.Add(hostFailedRetryDelay(attempts))
					if !hostReviewRetries(runErr) {
						availableAt = hostNoRetryAt
					}
				}
				h.log.Info("review lifecycle", "phase", "completed", "ref", ref, "session_id", claim.Job.SessionID, "job_id", jobID, "attempt_id", attemptID, "attempt", attempts, "head_sha", ShortSHA(claim.Job.HeadSHA), "status", status, "duration_ms", now.Sub(jobStart).Milliseconds(), "err", msg)
				if err := h.store.CompleteHostJob(cctx, store.HostJobCompleteInput{JobID: jobID, AttemptID: attemptID, Status: status, Error: msg, Now: now, AvailableAt: availableAt}); err != nil {
					if errors.Is(err, store.ErrHostStaleAttempt) && status == "canceled" {
						h.log.Debug("host: canceled job already stale", "ref", ref, "job_id", jobID, "attempt_id", attemptID, "attempt", attempts, "head_sha", ShortSHA(claim.Job.HeadSHA))
						return
					}
					h.log.Warn("host: failed to complete job", "job", jobID, "error", config.RedactString(err.Error()))
				}
			},
		}
		switch h.disp.Submit(job) {
		case SubmitQueued:
			h.log.Info("review lifecycle", "phase", "submitted", "ref", job.Ref, "pr_title", config.RedactString(claim.Title), "session_id", claim.Job.SessionID, "job_id", jobID, "attempt_id", attemptID, "attempt", attempts, "head_sha", ShortSHA(claim.Job.HeadSHA), "dedupe_key", ShortSHA(claim.Job.DedupeKey), "lease_seconds", int(heartbeatLease.Seconds()))
		case SubmitDuplicate:
			h.log.Info("review lifecycle", "phase", "duplicate", "ref", job.Ref, "session_id", claim.Job.SessionID, "job_id", jobID, "attempt_id", attemptID, "head_sha", ShortSHA(claim.Job.HeadSHA), "reason", "duplicate review already in flight")
			cleanupActive()
			stopHeartbeat()
			now := h.now().UTC()
			_ = h.store.ReleaseHostJob(ctx, store.HostJobReleaseInput{JobID: jobID, AttemptID: attemptID, Error: "duplicate review already in flight", Now: now, AvailableAt: now.Add(timeout + time.Minute), DiscardAttempt: true})
			continue
		case SubmitCoalesced:
			h.log.Info("review lifecycle", "phase", "coalesced", "ref", job.Ref, "session_id", claim.Job.SessionID, "job_id", jobID, "attempt_id", attemptID, "head_sha", ShortSHA(claim.Job.HeadSHA), "reason", "review already in flight for PR")
			cleanupActive()
			stopHeartbeat()
			now := h.now().UTC()
			_ = h.store.ReleaseHostJob(ctx, store.HostJobReleaseInput{JobID: jobID, AttemptID: attemptID, Error: "review already in flight for PR", Now: now, AvailableAt: now.Add(snap.interval), DiscardAttempt: true})
			continue
		case SubmitFull:
			cleanupActive()
			stopHeartbeat()
			now := h.now().UTC()
			_ = h.store.ReleaseHostJob(ctx, store.HostJobReleaseInput{JobID: jobID, AttemptID: attemptID, Error: "dispatcher rejected job", Now: now, AvailableAt: now.Add(snap.interval), DiscardAttempt: true})
			continue
		default:
			cleanupActive()
			stopHeartbeat()
			now := h.now().UTC()
			_ = h.store.ReleaseHostJob(ctx, store.HostJobReleaseInput{JobID: jobID, AttemptID: attemptID, Error: "dispatcher rejected job", Now: now, AvailableAt: now, DiscardAttempt: true})
			return nil
		}
	}
	return nil
}

func (h *HostRunner) startHostJobHeartbeat(ctx stdctx.Context, jobID, attemptID int64, attempt int, headSHA string, lease time.Duration, ref string) func() {
	headSHA = ShortSHA(headSHA)
	if jobID == 0 || attemptID == 0 {
		return func() {}
	}
	if lease <= 0 {
		lease = defaultHostJobLeaseDuration
	}
	hctx, cancel := stdctx.WithCancel(stdctx.WithoutCancel(ctx))
	go func() {
		ticker := time.NewTicker(hostJobHeartbeatInterval)
		defer ticker.Stop()
		for {
			select {
			case <-hctx.Done():
				return
			case <-ticker.C:
				now := h.now().UTC()
				cctx, ccancel := stdctx.WithTimeout(hctx, 10*time.Second)
				err := h.store.HeartbeatHostJob(cctx, store.HostJobHeartbeatInput{JobID: jobID, AttemptID: attemptID, Now: now, LeaseDuration: lease})
				ccancel()
				if errors.Is(err, stdctx.Canceled) {
					return
				}
				if errors.Is(err, store.ErrHostStaleAttempt) {
					h.log.Debug("host: job heartbeat stopped for stale attempt", "ref", ref, "job_id", jobID, "attempt_id", attemptID, "attempt", attempt, "head_sha", headSHA)
					return
				}
				if err != nil {
					h.log.Warn("host: job heartbeat failed", "ref", ref, "job_id", jobID, "attempt_id", attemptID, "attempt", attempt, "head_sha", headSHA, "error", config.RedactString(err.Error()))
					continue
				}
				h.log.Debug("host: job heartbeat", "ref", ref, "job_id", jobID, "attempt_id", attemptID, "attempt", attempt, "head_sha", headSHA, "lease_until", now.Add(lease).Format(time.RFC3339))
			}
		}
	}()
	return cancel
}

func hostJobLeaseDuration(timeout time.Duration) time.Duration {
	if timeout > 0 && timeout+time.Minute < defaultHostJobLeaseDuration {
		return timeout + time.Minute
	}
	return defaultHostJobLeaseDuration
}

// hostReviewRetries reports whether a failed review should be tried again. A request over the model window will not shrink on its own.
func hostReviewRetries(err error) bool {
	var ce *clierr.CLIError
	return !errors.As(err, &ce) || ce.Code != "provider.request_too_large"
}

func hostFailedRetryDelay(attempts int) time.Duration {
	if attempts < 1 {
		attempts = 1
	}
	shift := attempts - 1
	if shift > 4 {
		shift = 4
	}
	delay := hostFailedRetryBase << shift
	if delay > hostFailedRetryCap {
		return hostFailedRetryCap
	}
	return delay
}

func RunHost(ctx stdctx.Context, pool *Pool, runner *HostRunner) error {
	drain := func() error {
		syncDone := runner.waitThreadResolutionSync(threadResolutionSyncTimeout)
		if pool != nil {
			pool.Drain()
		}
		if !syncDone {
			return ErrHostRunnerStopTimeout
		}
		return nil
	}
	done := make(chan struct{})
	go func() {
		runner.Run(ctx)
		close(done)
	}()
	<-ctx.Done()
	select {
	case <-done:
		return drain()
	case <-time.After(runHostDrainGrace):
		if err := drain(); err != nil {
			return err
		}
		select {
		case <-done:
			return nil
		default:
			return ErrHostRunnerStopTimeout
		}
	}
}

func (h *HostRunner) waitThreadResolutionSync(timeout time.Duration) bool {
	h.mu.Lock()
	h.threadSyncStop = true
	active := h.threadSyncActive
	done := h.threadSyncDone
	h.mu.Unlock()
	if active == 0 {
		return true
	}
	if timeout <= 0 || done == nil {
		return false
	}
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	select {
	case <-done:
		return true
	case <-deadline.C:
		h.cancelThreadSyncs()
		return false
	}
}

func HashJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
