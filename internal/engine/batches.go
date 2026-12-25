package engine

import (
	stdctx "context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"time"

	"github.com/vanducng/miu-cr/internal/cli/clierr"
	enginectx "github.com/vanducng/miu-cr/internal/engine/context"
	"github.com/vanducng/miu-cr/internal/engine/diff"
)

const (
	defaultMaxBatchBytes = 600_000
	maxReviewBatches     = 24
	maxBatchHalvings     = 3
)

func maxBatchBytes(cfg SubagentConfig) int {
	if cfg.MaxBatchBytes > 0 {
		return cfg.MaxBatchBytes
	}
	return defaultMaxBatchBytes
}

// splitLargePlans keeps path order so files from one folder stay in one batch.
func splitLargePlans(plans []subagentPlan, limit int, opts enginectx.AssembleOptions) []subagentPlan {
	out := make([]subagentPlan, 0, len(plans))
	for _, plan := range plans {
		size := len(enginectx.AssembleContext(plan.files, opts).Text)
		if len(plan.files) < 2 || size <= limit {
			out = append(out, plan)
			continue
		}
		batches := packFiles(plan.files, limit, opts)
		slog.Info("review: large pass split", "pass", plan.name, "files", len(plan.files), "context_bytes", size, "batches", len(batches), "reason_code", "over_max_batch_bytes")
		for i, files := range batches {
			part := plan
			part.name = fmt.Sprintf("%s %d/%d", plan.name, i+1, len(batches))
			part.files = files
			part.partial = true
			out = append(out, part)
		}
	}
	for i := maxReviewBatches; i < len(out); i++ {
		out[i].skip = &clierr.CLIError{
			Code:    "engine.batch_limit",
			Message: fmt.Sprintf("the diff needs %d review passes, over the limit of %d", len(out), maxReviewBatches),
			Exit:    1,
		}
	}
	if len(out) > maxReviewBatches {
		slog.Warn("review: passes over the limit are not reviewed", "passes", len(out), "limit", maxReviewBatches, "reason_code", "batch_limit")
	}
	return out
}

func packFiles(files []diff.Diff, limit int, opts enginectx.AssembleOptions) [][]diff.Diff {
	opts.TokenBudget = 0
	sorted := append([]diff.Diff(nil), files...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].ReviewPath() < sorted[j].ReviewPath() })
	var batches [][]diff.Diff
	used := 0
	for _, f := range sorted {
		size := len(enginectx.AssembleContext([]diff.Diff{f}, opts).Text)
		if len(batches) == 0 || used+size > limit {
			batches = append(batches, nil)
			used = 0
		}
		last := len(batches) - 1
		batches[last] = append(batches[last], f)
		used += size
	}
	return batches
}

func halvePlan(plan subagentPlan) (subagentPlan, subagentPlan) {
	mid := len(plan.files) / 2
	a, b := plan, plan
	a.name, b.name = plan.name+"a", plan.name+"b"
	a.files, b.files = plan.files[:mid], plan.files[mid:]
	a.partial, b.partial = true, true
	return a, b
}

func requestTooLarge(err error) bool {
	var ce *clierr.CLIError
	return errors.As(err, &ce) && ce.Code == "provider.request_too_large"
}

func (e *Engine) runPlan(ctx stdctx.Context, req Request, plan subagentPlan, shared reviewSharedContext, opts enginectx.AssembleOptions, halvings int) []subagentRunResult {
	if plan.skip != nil {
		return []subagentRunResult{{name: plan.name, files: len(plan.files), err: plan.skip}}
	}
	if ctx.Err() != nil {
		return []subagentRunResult{{name: plan.name, files: len(plan.files), err: ctx.Err()}}
	}
	start := time.Now()
	assembled := enginectx.AssembleContext(plan.files, opts)
	var trace *ReviewTrace
	if shared.trace != nil {
		trace = &ReviewTrace{Sink: subagentTraceSink(plan.name, shared.trace.Sink)}
	}
	out, _, err := e.reviewOnce(ctx, req, assembled.Text, shared, joinPrompt(req.OperatorPrompt, plan.operatorPrompt), subagentInstruction(req.Instruction, plan), trace)
	if requestTooLarge(err) && halvings > 0 && len(plan.files) > 1 {
		slog.Warn("review: pass too large for the model, halving", "pass", plan.name, "files", len(plan.files), "context_bytes", len(assembled.Text), "reason_code", "request_too_large")
		a, b := halvePlan(plan)
		return append(e.runPlan(ctx, req, a, shared, opts, halvings-1), e.runPlan(ctx, req, b, shared, opts, halvings-1)...)
	}
	return []subagentRunResult{{
		name:    plan.name,
		files:   len(plan.files),
		out:     out,
		ms:      time.Since(start).Milliseconds(),
		err:     err,
		context: assembled,
		trace:   trace,
	}}
}
