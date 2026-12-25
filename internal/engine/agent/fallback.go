package agent

import (
	stdctx "context"
	"errors"
	"sync"

	"github.com/vanducng/miu-cr/internal/cli/clierr"
	"github.com/vanducng/miu-cr/internal/engine"
)

// ProviderRefused reports an error another provider account could get past: a
// spent or limited account, or a credential the provider does not take.
func ProviderRefused(err error) bool {
	var ce *clierr.CLIError
	if !errors.As(err, &ce) {
		return false
	}
	switch ce.Code {
	case codeRateLimited, codeAuthFailed, codeAuthExpired, "agent.oauth_unavailable", "agent.no_credentials":
		return true
	}
	return false
}

// Route is one provider a fallback agent may use, built on first use.
type Route struct {
	Name string
	New  func() (Agent, error)
}

type fallbackAgent struct {
	routes []Route
	report func(route string, err error)

	mu     sync.Mutex
	at     int
	agents []Agent
	ok     []bool
}

// NewFallback tries routes in order. When one refuses a call, that call and every
// later one move to the next, so finished passes are not paid for twice. report
// hears each refusal and each route's first success; it may be nil.
func NewFallback(routes []Route, report func(route string, err error)) Agent {
	if report == nil {
		report = func(string, error) {}
	}
	return &fallbackAgent{routes: routes, report: report, agents: make([]Agent, len(routes)), ok: make([]bool, len(routes))}
}

func (f *fallbackAgent) current() (int, Agent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.agents[f.at] == nil {
		a, err := f.routes[f.at].New()
		if err != nil {
			return f.at, nil, err
		}
		f.agents[f.at] = a
	}
	return f.at, f.agents[f.at], nil
}

// next moves past route i, once however many parallel passes it refused.
func (f *fallbackAgent) next(i int, err error) bool {
	f.mu.Lock()
	moved := f.at == i
	last := i == len(f.routes)-1
	if moved && !last {
		f.at++
	}
	f.mu.Unlock()
	if moved {
		f.report(f.routes[i].Name, err)
	}
	return !last
}

func (f *fallbackAgent) succeeded(i int) {
	f.mu.Lock()
	first := !f.ok[i]
	f.ok[i] = true
	f.mu.Unlock()
	if first {
		f.report(f.routes[i].Name, nil)
	}
}

func withFallback[T any](ctx stdctx.Context, f *fallbackAgent, call func(Agent) (T, error)) (T, error) {
	for {
		i, a, err := f.current()
		var out T
		if err == nil {
			out, err = call(a)
		}
		if err == nil {
			f.succeeded(i)
			return out, nil
		}
		if ctx.Err() != nil || !ProviderRefused(err) || !f.next(i, err) {
			return out, err
		}
	}
}

func (f *fallbackAgent) Review(ctx stdctx.Context, rc Context) (engine.ReviewOutput, error) {
	return withFallback(ctx, f, func(a Agent) (engine.ReviewOutput, error) { return a.Review(ctx, rc) })
}

type textReply struct {
	text  string
	usage engine.Usage
}

func (f *fallbackAgent) RepairPatch(ctx stdctx.Context, rr RepairRequest) (string, engine.Usage, error) {
	out, err := withFallback(ctx, f, func(a Agent) (textReply, error) {
		s, u, err := a.RepairPatch(ctx, rr)
		return textReply{s, u}, err
	})
	return out.text, out.usage, err
}

func (f *fallbackAgent) RelocateQuote(ctx stdctx.Context, rr RelocateRequest) (string, engine.Usage, error) {
	out, err := withFallback(ctx, f, func(a Agent) (textReply, error) {
		s, u, err := a.RelocateQuote(ctx, rr)
		return textReply{s, u}, err
	})
	return out.text, out.usage, err
}

func (f *fallbackAgent) JudgeReply(ctx stdctx.Context, rr ReplyJudgeRequest) (ReplyVerdict, error) {
	return withFallback(ctx, f, func(a Agent) (ReplyVerdict, error) { return a.JudgeReply(ctx, rr) })
}
