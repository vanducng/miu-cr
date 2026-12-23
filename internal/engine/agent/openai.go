package agent

import (
	stdctx "context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	openai "github.com/openai/openai-go/v3"
	openaiopt "github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/shared"

	"github.com/vanducng/miu-cr/internal/config"
	"github.com/vanducng/miu-cr/internal/engine"
	"github.com/vanducng/miu-cr/internal/engine/gitcmd"
	enginetools "github.com/vanducng/miu-cr/internal/engine/tools"
)

// classifyOpenAIErr types a proven OpenAI-compatible API status into the stable
// taxonomy; an unrecognized error keeps the bare %w wrap so the ctx error chain
// survives to the review-layer errors.Is.
func classifyOpenAIErr(err error) error {
	var apiErr *openai.Error
	if errors.As(err, &apiErr) {
		if c := classifyStatus(apiErr.StatusCode, err.Error(), hintLoginOpenAI, codeAuthFailed); c != nil {
			c.Cause = err // preserve the SDK error for errors.Is/As
			withRetryAfter(c, apiErr.Response)
			return c
		}
	}
	return fmt.Errorf("agent: chat.completions: %w", err)
}

// openaiClient is the subset of the OpenAI SDK the agent needs; satisfied by the
// real client and a fake in tests so the parse/tool loop runs without network.
type openaiClient interface {
	create(ctx stdctx.Context, params openai.ChatCompletionNewParams) (*openai.ChatCompletion, error)
}

type sdkOpenAIClient struct {
	sdk    openai.Client
	limits callLimits
}

func (c sdkOpenAIClient) create(ctx stdctx.Context, params openai.ChatCompletionNewParams) (*openai.ChatCompletion, error) {
	return boundedCall(ctx, c.limits, "openai.chat", func(ctx stdctx.Context, budget time.Duration) (*openai.ChatCompletion, error) {
		return c.sdk.Chat.Completions.New(ctx, params, openaiopt.WithRequestTimeout(budget))
	})
}

// openaiAgent is an OpenAI-compatible (chat-completions + tool-use) Agent.
type openaiAgent struct {
	client      openaiClient
	model       string
	timeout     time.Duration
	temperature float64
	thinking    string
}

func newOpenAIAgent(creds Credentials, timeout time.Duration) *openaiAgent {
	baseURL := strings.TrimRight(creds.BaseURL, "/")
	if baseURL == "" {
		baseURL = config.DefaultOpenAIBaseURL
	}
	// The job deadline (WithTimeout in Review) owns the total wall clock; each call
	// gets min(call_timeout, time left) from boundedCall, never more than the job.
	opts := []openaiopt.RequestOption{
		openaiopt.WithHTTPClient(providerHTTPClient()),
		openaiopt.WithAPIKey(creds.APIKey),
		openaiopt.WithBaseURL(baseURL),
		openaiopt.WithMaxRetries(0),
	}
	sdk := openai.NewClient(opts...)
	return &openaiAgent{client: sdkOpenAIClient{sdk: sdk, limits: callLimits{cap: creds.CallTimeout, job: timeout}}, model: creds.Model, timeout: timeout, temperature: creds.Temperature, thinking: creds.Thinking}
}

// openAIReasoningEffort maps an effort level to the SDK constant (default medium).
func openAIReasoningEffort(effort string) shared.ReasoningEffort {
	switch effort {
	case "low":
		return shared.ReasoningEffortLow
	case "high":
		return shared.ReasoningEffortHigh
	default:
		return shared.ReasoningEffortMedium
	}
}

func openAITools() []openai.ChatCompletionToolUnionParam {
	specs := enginetools.Specs()
	out := make([]openai.ChatCompletionToolUnionParam, 0, len(specs))
	for _, spec := range specs {
		params := map[string]any{
			"type":       "object",
			"properties": spec.Properties,
			"required":   spec.Required,
		}
		out = append(out, openai.ChatCompletionFunctionTool(shared.FunctionDefinitionParam{
			Name:        spec.Name,
			Description: openai.String(spec.Description),
			Parameters:  shared.FunctionParameters(params),
		}))
	}
	return out
}

// RepairPatch issues one tools-less, code-only chat completion and returns the
// fence-stripped, trimmed reply (lockstep with anthropicAgent.RepairPatch).
func (a *openaiAgent) RepairPatch(ctx stdctx.Context, rr RepairRequest) (string, engine.Usage, error) {
	if a.timeout > 0 {
		var cancel stdctx.CancelFunc
		ctx, cancel = stdctx.WithTimeout(ctx, a.timeout)
		defer cancel()
	}
	repairParams := openai.ChatCompletionNewParams{
		Model: shared.ChatModel(a.model),
		Messages: []openai.ChatCompletionMessageParamUnion{
			openai.SystemMessage(repairSystemPrompt),
			openai.UserMessage(BuildRepairPrompt(rr)),
		},
	}
	if isOpenAIReasoningModel(a.model) {
		repairParams.MaxCompletionTokens = openai.Int(int64(repairMaxTokens))
	} else {
		repairParams.Temperature = openai.Float(a.temperature)
		repairParams.MaxTokens = openai.Int(int64(repairMaxTokens))
	}
	resp, err := retryProviderCall(ctx, rr.ProviderRetry, nil, "openai.repair", func() (*openai.ChatCompletion, error) {
		return a.client.create(ctx, repairParams)
	}, classifyOpenAIErr, openAIProviderRetryable)
	if err != nil {
		return "", engine.Usage{}, err
	}
	if len(resp.Choices) == 0 {
		return "", engine.Usage{}, fmt.Errorf("agent: empty completion (no choices)")
	}
	cached := resp.Usage.PromptTokensDetails.CachedTokens
	u := engine.Usage{
		InputTokens:     resp.Usage.PromptTokens - cached,
		OutputTokens:    resp.Usage.CompletionTokens,
		CacheReadTokens: cached,
	}
	return parseRepairReply(resp.Choices[0].Message.Content), u, nil
}

// RelocateQuote issues one tools-less, code-only chat completion and returns
// the fence-stripped, trimmed reply (lockstep with anthropicAgent.RelocateQuote).
func (a *openaiAgent) RelocateQuote(ctx stdctx.Context, rr RelocateRequest) (string, engine.Usage, error) {
	if a.timeout > 0 {
		var cancel stdctx.CancelFunc
		ctx, cancel = stdctx.WithTimeout(ctx, a.timeout)
		defer cancel()
	}
	relocateParams := openai.ChatCompletionNewParams{
		Model: shared.ChatModel(a.model),
		Messages: []openai.ChatCompletionMessageParamUnion{
			openai.SystemMessage(relocateSystemPrompt),
			openai.UserMessage(BuildRelocatePrompt(rr)),
		},
	}
	if isOpenAIReasoningModel(a.model) {
		relocateParams.MaxCompletionTokens = openai.Int(int64(relocateMaxTokens))
	} else {
		relocateParams.Temperature = openai.Float(a.temperature)
		relocateParams.MaxTokens = openai.Int(int64(relocateMaxTokens))
	}
	resp, err := retryProviderCall(ctx, rr.ProviderRetry, nil, "openai.relocate", func() (*openai.ChatCompletion, error) {
		return a.client.create(ctx, relocateParams)
	}, classifyOpenAIErr, openAIProviderRetryable)
	if err != nil {
		return "", engine.Usage{}, err
	}
	if len(resp.Choices) == 0 {
		return "", engine.Usage{}, fmt.Errorf("agent: empty completion (no choices)")
	}
	cached := resp.Usage.PromptTokensDetails.CachedTokens
	u := engine.Usage{
		InputTokens:     resp.Usage.PromptTokens - cached,
		OutputTokens:    resp.Usage.CompletionTokens,
		CacheReadTokens: cached,
	}
	return parseRepairReply(resp.Choices[0].Message.Content), u, nil
}

func (a *openaiAgent) Review(ctx stdctx.Context, rc Context) (engine.ReviewOutput, error) {
	// The ctx deadline (below) owns the wall clock; each turn checks ctx.Err()
	// rather than tracking a parallel manual deadline.
	if a.timeout > 0 {
		var cancel stdctx.CancelFunc
		ctx, cancel = stdctx.WithTimeout(ctx, a.timeout)
		defer cancel()
	}
	if rc.Runner == nil {
		rc.Runner = gitcmd.New()
	}

	userPrompt := BuildUserPrompt(PromptParts{Rules: rc.Rules, SemanticContext: rc.SemanticContext, ProjectContext: rc.ProjectContext, RelatedContext: rc.RelatedContext, WantDiagram: rc.WantDiagram, Instruction: rc.Instruction, Conversation: rc.Conversation, Diff: rc.Text, Format: rc.PromptFormat})
	system := reviewSystemPrompt(rc.PromptFormat, rc.OperatorPrompt)
	rc.Trace.SetSystemPrompt(system)
	rc.Trace.SetModel(string(config.KindOpenAI), a.model)
	rc.Trace.SetPrompt(userPrompt)
	messages := []openai.ChatCompletionMessageParamUnion{
		openai.SystemMessage(system),
		openai.UserMessage(userPrompt),
	}
	params := openai.ChatCompletionNewParams{
		Model:    shared.ChatModel(a.model),
		Messages: messages,
		Tools:    openAITools(),
	}
	// Reasoning models (o-series/gpt-5) reject temperature != 1 AND max_tokens (they
	// require max_completion_tokens) on Chat Completions; drive depth via
	// reasoning_effort. Plain chat models take the configured temperature (0 by
	// default) and max_tokens (the newer field lags on some OpenAI-compatible gateways).
	if isOpenAIReasoningModel(a.model) {
		params.MaxCompletionTokens = openai.Int(int64(maxTokens))
		if wantOn, effort := thinkingSetting(a.thinking); wantOn {
			params.ReasoningEffort = openAIReasoningEffort(effort)
		}
	} else {
		params.Temperature = openai.Float(a.temperature)
		params.MaxTokens = openai.Int(int64(maxTokens))
	}

	emptyRounds := 0
	var usage engine.Usage
	maxTurns := toolTurns(rc.Tools)
	// Loop past maxTurns by maxEmptyRounds: once tools are withdrawn on turn
	// maxTurns-1 the forced finalize gets the same bounded JSON-repair rounds an
	// interior turn gets (params.Tools stays nil), rather than discarding the whole
	// attempt to a full retry on one non-JSON reply.
	for turn := 0; turn < maxTurns+maxEmptyRounds; turn++ {
		if err := ctx.Err(); err != nil {
			return engine.ReviewOutput{}, err
		}
		rc.progress(fmt.Sprintf("thinking… (turn %d)", turn+1))

		// Final allowed turn: withdraw the tools so the model can no longer keep
		// exploring and must answer, and append the finalize nudge so a
		// budget-exhausted large diff yields a real review, not a hard failure.
		if turn == maxTurns-1 {
			params.Tools = nil
			params.Messages = append(params.Messages, openai.UserMessage(forceFinalizeNudge))
		}

		resp, err := retryProviderCall(ctx, rc.ProviderRetry, rc.Progress, "openai.chat", func() (*openai.ChatCompletion, error) {
			return a.client.create(ctx, params)
		}, classifyOpenAIErr, openAIProviderRetryable)
		if err != nil {
			return engine.ReviewOutput{}, err
		}
		if len(resp.Choices) == 0 {
			return engine.ReviewOutput{}, fmt.Errorf("agent: empty completion (no choices)")
		}
		// OpenAI prompt_tokens INCLUDES cached; subtract so InputTokens stays uncached.
		cached := resp.Usage.PromptTokensDetails.CachedTokens
		usage.InputTokens += resp.Usage.PromptTokens - cached
		usage.OutputTokens += resp.Usage.CompletionTokens
		usage.CacheReadTokens += cached
		// OpenAI does not return raw reasoning text; capture token count only.
		if rc.CaptureReasoning {
			if rt := resp.Usage.CompletionTokensDetails.ReasoningTokens; rt > 0 {
				rc.Trace.SetReasoning("openai", "[hidden by provider]", rt)
			}
		}
		msg := resp.Choices[0].Message
		params.Messages = append(params.Messages, msg.ToParam())

		if len(msg.ToolCalls) == 0 {
			if out, ok := parseFindings(msg.Content); ok {
				out.Usage = usage
				rc.Trace.SetFinalResponse(msg.Content)
				return out, nil
			}
			emptyRounds++
			if emptyRounds >= maxEmptyRounds {
				// Keep the unparseable reply: without it this failure is undiagnosable.
				rc.Trace.SetFinalResponse(msg.Content)
				return engine.ReviewOutput{}, fmt.Errorf("agent: model produced no tool calls and no parseable findings after %d rounds", emptyRounds)
			}
			params.Messages = append(params.Messages, openai.UserMessage(
				"You did not call a tool and did not return valid findings JSON. Reply with ONLY the JSON object {\"findings\":[...]} as specified, no prose, no markdown fences."))
			continue
		}
		emptyRounds = 0
		// Capture the prose accompanying the tool calls (why this turn) before it's
		// dropped; a tools-free turn's content is the final answer, handled above.
		rc.Trace.RecordTurnReason(turn, msg.Content)
		for _, tc := range msg.ToolCalls {
			fn := tc.Function
			out, isErr := runTool(ctx, rc, turn, fn.Name, json.RawMessage(fn.Arguments))
			if isErr {
				out = "ERROR: " + out
			}
			params.Messages = append(params.Messages, openai.ToolMessage(out, tc.ID))
		}
	}
	return engine.ReviewOutput{}, fmt.Errorf("agent: forced finalization produced no parseable findings after %d turns", maxTurns+maxEmptyRounds)
}
