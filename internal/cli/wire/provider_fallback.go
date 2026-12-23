package wire

import (
	stdctx "context"
	"time"

	"github.com/vanducng/miu-cr/internal/config"
	"github.com/vanducng/miu-cr/internal/engine/agent"
	"github.com/vanducng/miu-cr/internal/serve"
)

// newHostAgent builds the agent for resolved credentials, moving to the job's
// other providers when one refuses a call.
func newHostAgent(ctx stdctx.Context, creds agent.Credentials, timeout time.Duration, callTimeout string, fb serve.ProviderFallback) (agent.Agent, error) {
	first, err := agent.New(creds, timeout)
	if err != nil || fb.OnProvider == nil {
		return first, err
	}
	routes := []agent.Route{{Name: fb.Route, New: func() (agent.Agent, error) { return first, nil }}}
	for _, r := range fb.Next {
		routes = append(routes, agent.Route{Name: r.Name, New: func() (agent.Agent, error) {
			c, err := resolveRoute(ctx, r, callTimeout)
			if err != nil {
				return nil, err
			}
			c.Thinking = creds.Thinking
			return agent.New(c, timeout)
		}})
	}
	return agent.NewFallback(routes, fb.OnProvider), nil
}

func resolveRoute(ctx stdctx.Context, r config.ProviderRoute, callTimeout string) (agent.Credentials, error) {
	return agent.Resolve(agent.ResolveInput{
		Ctx: ctx, Provider: string(r.Kind), APIKey: r.APIKey, AuthToken: r.AuthToken, BaseURL: r.BaseURL,
		Auth: r.Auth, Model: r.Model, CallTimeout: callTimeout, OAuthResolver: oauthResolver(),
	})
}
