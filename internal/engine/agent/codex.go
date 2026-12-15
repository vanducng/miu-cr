package agent

import (
	"bufio"
	"bytes"
	stdctx "context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/vanducng/miu-cr/internal/cli/clierr"
	"github.com/vanducng/miu-cr/internal/config"
	"github.com/vanducng/miu-cr/internal/engine"
	"github.com/vanducng/miu-cr/internal/engine/gitcmd"
	enginetools "github.com/vanducng/miu-cr/internal/engine/tools"
)

// codexAgent speaks the codex backend (chatgpt.com/backend-api/codex) Responses
// protocol with an OAuth Bearer token, so reviews run on the user's ChatGPT
// plan. The request shape is reverse-engineered from the codex CLI and verified
// only against the fake in codex_test.go; the LIVE call is smoke-gated. It
// implements the same Agent interface and emits the identical findings contract
// as the Anthropic/OpenAI paths.
type codexAgent struct {
	httpClient *http.Client
	backendURL string // <BackendBaseURL>/responses
	token      string
	accountID  string
	model      string
	timeout    time.Duration
	thinking   string
	refresh    func(ctx stdctx.Context) (string, error) // 401 -> new access token
}

// classifyCodexStatus types a proven codex backend status into the stable
// taxonomy (OAuth ⇒ auth_expired on 401/403). Returns nil for an unclassified
// status so the caller keeps its bare %w error. msg is redacted defensively.
func classifyCodexStatus(status int, msg string) *clierr.CLIError {
	return classifyStatus(status, msg, hintLoginOpenAI, codeAuthExpired)
}

func newCodexAgent(creds Credentials, timeout time.Duration) *codexAgent {
	hc := creds.HTTPClient
	if hc == nil {
		hc = http.DefaultClient
	}
	return &codexAgent{
		httpClient: hc,
		backendURL: strings.TrimRight(creds.BaseURL, "/") + "/responses",
		token:      creds.OAuthToken,
		accountID:  creds.OAuthAccountID,
		model:      creds.Model,
		timeout:    timeout,
		thinking:   creds.Thinking,
		refresh:    creds.OAuthRefresh,
	}
}

// codexReq is the Responses API request body. store:false keeps the call
// stateless (no server-side session); tools mirror the Anthropic/OpenAI loop.
// Note: NO temperature field — gpt-5.x reasoning models on the Responses API
// reject/ignore temperature (determinism is governed by reasoning, not
// sampling), so [review].temperature deliberately does not apply to codex.
type codexReq struct {
	Model           string          `json:"model"`
	Instructions    string          `json:"instructions"`
	Input           []codexItem     `json:"input"`
	Tools           []codexTool     `json:"tools,omitempty"`
	Store           bool            `json:"store"`
	MaxOutputTokens int             `json:"max_output_tokens,omitempty"`
	Reasoning       *codexReasoning `json:"reasoning,omitempty"`
	// The codex backend requires stream:true ("Stream must be set to true"); the
	// response is an SSE stream parsed in post().
	Stream bool `json:"stream"`
}

// codexReasoning sets the reasoning effort for the gpt-5.x reasoning model
// (the Responses API thinking knob). Omitted → the backend's default effort.
type codexReasoning struct {
	Effort string `json:"effort"`
}

type codexItem struct {
	Type    string         `json:"type,omitempty"`
	Role    string         `json:"role,omitempty"`
	Content []codexContent `json:"content,omitempty"`
	// function_call echo (store:false ⇒ we resend the assistant's call so the
	// server has it): needs name + arguments, not just call_id.
	CallID    string `json:"call_id,omitempty"`
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments,omitempty"`
	// function_call_output items:
	Output string `json:"output,omitempty"`
}

type codexContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type codexTool struct {
	Type        string         `json:"type"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

// codexResp is the subset of the Responses output we parse: assistant text and
// function_call items (the tool loop).
type codexOutItem struct {
	Type      string `json:"type"`
	Name      string `json:"name"`
	CallID    string `json:"call_id"`
	Arguments string `json:"arguments"`
	Content   []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
}

type codexResp struct {
	Status string `json:"status"`
	Error  *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
		Code    string `json:"code"`
	} `json:"error"`
	Output []codexOutItem `json:"output"`
}

func codexTools() []codexTool {
	specs := enginetools.Specs()
	out := make([]codexTool, 0, len(specs))
	for _, spec := range specs {
		out = append(out, codexTool{
			Type:        "function",
			Name:        spec.Name,
			Description: spec.Description,
			Parameters: map[string]any{
				"type":       "object",
				"properties": spec.Properties,
				"required":   spec.Required,
			},
		})
	}
	return out
}

// RepairPatch issues one tools-less, code-only Responses completion over the
// same SSE/stream path as Review (stream:true, entitled model id) and returns
// the fence-stripped, trimmed reply (lockstep with the SDK backends).
func (a *codexAgent) RepairPatch(ctx stdctx.Context, rr RepairRequest) (string, engine.Usage, error) {
	if a.timeout > 0 {
		var cancel stdctx.CancelFunc
		ctx, cancel = stdctx.WithTimeout(ctx, a.timeout)
		defer cancel()
	}
	resp, err := a.post(ctx, rr.ProviderRetry, nil, codexReq{
		Model:        a.model,
		Instructions: repairSystemPrompt,
		Input: []codexItem{{
			Type:    "message",
			Role:    "user",
			Content: []codexContent{{Type: "input_text", Text: BuildRepairPrompt(rr)}},
		}},
		Store:           false,
		Stream:          true,
		MaxOutputTokens: repairMaxTokens,
	})
	if err != nil {
		return "", engine.Usage{}, err
	}
	var text strings.Builder
	for _, o := range resp.Output {
		if o.Type != "message" {
			continue
		}
		for _, c := range o.Content {
			if c.Type == "output_text" || c.Type == "text" {
				text.WriteString(c.Text)
			}
		}
	}
	// codex SSE usage is not parsed (its Review path is unmetered too); zero usage.
	return parseRepairReply(text.String()), engine.Usage{}, nil
}

// RelocateQuote issues one tools-less, code-only Responses completion over the
// same SSE/stream path as Review and returns the fence-stripped, trimmed reply
// (lockstep with the SDK backends).
func (a *codexAgent) RelocateQuote(ctx stdctx.Context, rr RelocateRequest) (string, engine.Usage, error) {
	if a.timeout > 0 {
		var cancel stdctx.CancelFunc
		ctx, cancel = stdctx.WithTimeout(ctx, a.timeout)
		defer cancel()
	}
	resp, err := a.post(ctx, rr.ProviderRetry, nil, codexReq{
		Model:        a.model,
		Instructions: relocateSystemPrompt,
		Input: []codexItem{{
			Type:    "message",
			Role:    "user",
			Content: []codexContent{{Type: "input_text", Text: BuildRelocatePrompt(rr)}},
		}},
		Store:           false,
		Stream:          true,
		MaxOutputTokens: relocateMaxTokens,
	})
	if err != nil {
		return "", engine.Usage{}, err
	}
	var text strings.Builder
	for _, o := range resp.Output {
		if o.Type != "message" {
			continue
		}
		for _, c := range o.Content {
			if c.Type == "output_text" || c.Type == "text" {
				text.WriteString(c.Text)
			}
		}
	}
	// codex SSE usage is not parsed (its Review path is unmetered too); zero usage.
	return parseRepairReply(text.String()), engine.Usage{}, nil
}

func (a *codexAgent) Review(ctx stdctx.Context, rc Context) (engine.ReviewOutput, error) {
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
	rc.Trace.SetModel("codex", a.model)
	rc.Trace.SetPrompt(userPrompt)
	input := []codexItem{{
		Type: "message",
		Role: "user",
		Content: []codexContent{{
			Type: "input_text",
			Text: userPrompt,
		}},
	}}

	emptyRounds := 0
	maxTurns := toolTurns(rc.Tools)
	// Loop past maxTurns by maxEmptyRounds so the forced finalize (tools withdrawn
	// on turn maxTurns-1) gets the same bounded JSON-repair rounds an interior turn
	// gets, rather than discarding the whole attempt to a full retry on one non-JSON
	// reply. req is rebuilt each turn, so tools stay withdrawn via turn >= maxTurns-1.
	for turn := 0; turn < maxTurns+maxEmptyRounds; turn++ {
		if err := ctx.Err(); err != nil {
			return engine.ReviewOutput{}, err
		}
		rc.progress(fmt.Sprintf("thinking… (turn %d)", turn+1))
		req := codexReq{
			Model:        a.model,
			Instructions: system,
			Input:        input,
			Tools:        codexTools(),
			Store:        false,
			Stream:       true,
		}
		// codex IS a reasoning model, so "auto"/level → set its reasoning effort;
		// "off" leaves the backend default. (No temperature on this transport.)
		// CaptureReasoning is a no-op here: the Responses API exposes reasoning as an
		// effort knob, not returned content blocks, so there is nothing to capture.
		if wantOn, effort := thinkingSetting(a.thinking); wantOn {
			req.Reasoning = &codexReasoning{Effort: effort}
		}
		// Final exploration turn onward: withdraw tools (req is rebuilt each turn, so
		// this must persist through the repair rounds) so the model must answer. The
		// finalize nudge is added to input once; later turns are JSON-repair rounds.
		if turn >= maxTurns-1 {
			req.Tools = nil
		}
		if turn == maxTurns-1 {
			input = append(input, codexItem{Type: "message", Role: "user",
				Content: []codexContent{{Type: "input_text", Text: forceFinalizeNudge}}})
			req.Input = input
		}

		resp, err := a.post(ctx, rc.ProviderRetry, rc.Progress, req)
		if err != nil {
			return engine.ReviewOutput{}, err
		}

		toolItems, finalText := a.dispatch(ctx, rc, turn, resp)
		if len(toolItems) == 0 {
			if out, ok := parseFindings(finalText); ok {
				rc.Trace.SetFinalResponse(finalText)
				return out, nil
			}
			emptyRounds++
			if emptyRounds >= maxEmptyRounds {
				// Keep the unparseable reply: without it this failure is undiagnosable.
				rc.Trace.SetFinalResponse(finalText)
				return engine.ReviewOutput{}, fmt.Errorf("agent: model produced no tool calls and no parseable findings after %d rounds", emptyRounds)
			}
			input = append(input, codexItem{Type: "message", Role: "user",
				Content: []codexContent{{Type: "input_text", Text: "You did not call a tool and did not return valid findings JSON. Reply with ONLY the JSON object {\"findings\":[...]} as specified, no prose, no markdown fences."}}})
			continue
		}
		emptyRounds = 0
		input = append(input, toolItems...)
	}
	return engine.ReviewOutput{}, fmt.Errorf("agent: forced finalization produced no parseable findings after %d turns", maxTurns+maxEmptyRounds)
}

// dispatch runs every function_call in resp, returning function_call_output
// items (echoing back the assistant's function_call first, per the Responses
// protocol) and the concatenated assistant text (candidate final answer).
func (a *codexAgent) dispatch(ctx stdctx.Context, rc Context, turn int, resp *codexResp) ([]codexItem, string) {
	var items []codexItem
	var text strings.Builder
	for _, o := range resp.Output {
		switch o.Type {
		case "message":
			for _, c := range o.Content {
				if c.Type == "output_text" || c.Type == "text" {
					text.WriteString(c.Text)
				}
			}
		case "function_call":
			out, isErr := runTool(ctx, rc, turn, o.Name, json.RawMessage(o.Arguments))
			if isErr {
				out = "ERROR: " + out
			}
			items = append(items,
				codexItem{Type: "function_call", CallID: o.CallID, Name: o.Name, Arguments: o.Arguments},
				codexItem{Type: "function_call_output", CallID: o.CallID, Output: out},
			)
		}
	}
	// When tools were called, the prose is the model's why for this turn; capture
	// it before it's dropped (a tools-free turn's text is the final answer).
	if len(items) > 0 && text.Len() > 0 {
		rc.Trace.RecordTurnReason(turn, text.String())
	}
	return items, text.String()
}

// post sends one Responses request with bounded jittered backoff on a transient
// failure (429/502/503/504 or a response.failed SSE event), matching the
// retry the SDK backends already get. The sleep is always gated on ctx so a
// cancel/deadline aborts promptly; on give-up a 429 surfaces the usage-cap reset
// window. The response body is never logged; errors carry only a status code.
func (a *codexAgent) post(ctx stdctx.Context, retry config.ProviderRetry, progress func(string), body codexReq) (*codexResp, error) {
	policy := resolveProviderRetryPolicy(retry, codexMaxAttempts-1)
	if strings.TrimSpace(retry.InitialBackoff) == "" {
		policy.initialBackoff = codexBaseBackoff
	}
	if strings.TrimSpace(retry.MaxBackoff) == "" {
		policy.maxBackoff = codexMaxBackoff
	}
	if strings.TrimSpace(retry.MaxElapsed) == "" {
		policy.maxElapsed = 0
	}
	var lastTransient *codexRetryable
	start := time.Now()
	for attempt := 0; attempt <= policy.maxRetries; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		resp, err := callWithWaitProgress(ctx, progress, "codex.responses", func() (*codexResp, error) {
			return a.postOnce(ctx, body)
		})
		if err == nil {
			return resp, nil
		}
		var tr *codexRetryable
		if !errors.As(err, &tr) {
			return nil, err // ctx error or a terminal typed/bare error
		}
		lastTransient = tr
		if attempt == policy.maxRetries {
			break
		}
		var suggested time.Duration
		if tr.retryAfter > 0 {
			suggested = tr.retryAfter
		} else if tr.resetsIn > 0 {
			suggested = tr.resetsIn
		}
		wait := providerBackoff(policy, attempt+1, suggested)
		if policy.maxElapsed > 0 {
			remaining := policy.maxElapsed - time.Since(start)
			if remaining <= 0 {
				break
			}
			if wait > remaining {
				wait = remaining
			}
		}
		if progress != nil {
			progress(fmt.Sprintf("provider retry %d/%d for codex.responses after %s; waiting %s", attempt+1, policy.maxRetries, tr, wait))
		}
		if serr := sleepCtx(ctx, wait); serr != nil {
			return nil, serr
		}
	}
	if lastTransient.status == http.StatusTooManyRequests {
		ce := lastTransient.rateLimitError()
		ce.Cause = lastTransient
		return nil, ce
	}
	if c := classifyCodexStatus(lastTransient.status, lastTransient.msg); c != nil {
		c.Cause = lastTransient // preserve the transient chain for errors.Is/As
		return nil, c
	}
	return nil, &clierr.CLIError{Code: codeUnavailable, Message: config.RedactString(lastTransient.msg), Hint: "provider unavailable - retry shortly", Exit: 1, Retry: true, Cause: lastTransient}
}

// postOnce performs a single Responses request, retrying once on a 401 after a
// token refresh. A transient failure (retryable status or response.failed)
// returns a *codexRetryable for the post() loop; everything else is terminal.
func (a *codexAgent) postOnce(ctx stdctx.Context, body codexReq) (*codexResp, error) {
	resp, err := a.do(ctx, body, a.token)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized && a.refresh != nil {
		resp.Body.Close()
		tok, rerr := a.refresh(ctx)
		if rerr != nil {
			if isCtxErr(rerr) {
				return nil, fmt.Errorf("agent: codex auth refresh failed: %w", rerr)
			}
			// A transient refresh failure (network/DNS/5xx from the OAuth endpoint,
			// signaled via clierr.Retry) leaves the credential possibly valid: surface
			// it as retryable, not as a re-login prompt. A real rejection (invalid /
			// expired refresh token) stays auth_expired. Either way preserve rerr.
			var rce *clierr.CLIError
			if errors.As(rerr, &rce) && rce.Retry {
				return nil, &clierr.CLIError{
					Code:      codeUnavailable,
					Message:   config.RedactString("codex auth refresh failed: " + rerr.Error()),
					Hint:      "auth refresh temporarily failed — retry shortly",
					Exit:      1,
					Retry:     true,
					SafeRetry: true,
					Cause:     rerr,
				}
			}
			c := classifyCodexStatus(http.StatusUnauthorized, "codex auth refresh failed: "+rerr.Error())
			c.Cause = rerr
			return nil, c
		}
		a.token = tok
		resp, err = a.do(ctx, body, a.token)
		if err != nil {
			return nil, err
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		msg := config.RedactString(fmt.Sprintf("codex backend status %d: %s", resp.StatusCode, strings.TrimSpace(string(b))))
		if codexRetryStatus(resp.StatusCode) {
			return nil, &codexRetryable{
				status:     resp.StatusCode,
				resetsIn:   parseResetsIn(string(b)),
				retryAfter: parseRetryAfter(resp.Header),
				msg:        msg,
			}
		}
		if c := classifyCodexStatus(resp.StatusCode, msg); c != nil {
			return nil, c
		}
		return nil, fmt.Errorf("agent: %s", msg)
	}
	return parseCodexSSE(resp.Body)
}

// parseCodexSSE reads the Responses SSE stream and returns the final response
// object from the response.completed event. Deltas are ignored: only the
// terminal event carries the full output we parse. response.failed / an error
// event surfaces as a typed error.
func parseCodexSSE(r io.Reader) (*codexResp, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 32<<20) // events can be large (encrypted reasoning)
	var done []codexOutItem                     // accumulated from output_item.done events
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(line[len("data:"):])
		if data == "" || data == "[DONE]" {
			continue
		}
		var ev struct {
			Type     string        `json:"type"`
			Response *codexResp    `json:"response"`
			Item     *codexOutItem `json:"item"`
			Error    *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			continue // skip non-JSON keep-alives / partial frames
		}
		if ev.Error != nil {
			if ce := codexContextWindowError("", "", ev.Error.Message); ce != nil {
				return nil, ce
			}
			return nil, fmt.Errorf("agent: codex stream error: %s", ev.Error.Message)
		}
		switch ev.Type {
		case "response.output_item.done":
			if ev.Item != nil {
				done = append(done, *ev.Item)
			}
		case "response.completed", "response.incomplete":
			if ev.Response != nil {
				if ev.Response.Error != nil {
					if ce := codexContextWindowError(ev.Response.Error.Type, ev.Response.Error.Code, ev.Response.Error.Message); ce != nil {
						return nil, ce
					}
					return nil, fmt.Errorf("agent: codex response error: %s", ev.Response.Error.Message)
				}
				if len(ev.Response.Output) == 0 {
					ev.Response.Output = done // some streams deliver items only via output_item.done
				}
				return ev.Response, nil
			}
			return &codexResp{Output: done}, nil
		case "response.failed":
			msg := "codex response failed"
			var errType, errCode string
			if ev.Response != nil && ev.Response.Error != nil {
				errType, errCode = ev.Response.Error.Type, ev.Response.Error.Code
				if ce := codexContextWindowError(errType, errCode, ev.Response.Error.Message); ce != nil {
					return nil, ce
				}
				msg = config.RedactString(fmt.Sprintf("codex response failed: %s", ev.Response.Error.Message))
			}
			// The Responses API emits response.failed for PERMANENT errors too
			// (invalid_request_error, content policy). Retrying those only wastes
			// attempts: surface them as terminal; only transient failures retry.
			if codexFailurePermanent(errType, errCode) {
				return nil, fmt.Errorf("agent: %s", msg)
			}
			return nil, &codexRetryable{failed: true, msg: msg}
		}
	}
	if err := sc.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return nil, fmt.Errorf("agent: codex SSE event exceeded the read buffer (oversized reasoning content): %w", err)
		}
		return nil, fmt.Errorf("agent: read codex stream: %w", err)
	}
	return nil, fmt.Errorf("agent: codex stream ended without a completed response")
}

func (a *codexAgent) do(ctx stdctx.Context, body codexReq, token string) (*http.Response, error) {
	buf, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("agent: encode codex request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.backendURL, bytes.NewReader(buf))
	if err != nil {
		return nil, fmt.Errorf("agent: build codex request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	if a.accountID != "" {
		req.Header.Set("ChatGPT-Account-ID", a.accountID)
	}
	req.Header.Set("OpenAI-Beta", "responses=experimental")
	req.Header.Set("Accept", "text/event-stream")
	// The codex backend gates which models a ChatGPT account may use by the
	// originator; without it every model is rejected as "not supported".
	req.Header.Set("originator", "codex_cli_rs")
	req.Header.Set("User-Agent", "miucr (+https://github.com/vanducng/miu-cr)")
	return a.httpClient.Do(req)
}
