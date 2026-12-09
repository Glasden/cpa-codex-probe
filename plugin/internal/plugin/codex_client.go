package plugin

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type ProgressUpdate struct {
	Status           string
	TTFTMs           int64
	Reply            string
	ReasoningSummary string
	ActualModel      string
	ActualEffort     string
	ResponseID       string
	RequestID        string
	ModelsETag       string
}

type CodexClient struct{}

func NewCodexClient() *CodexClient {
	return &CodexClient{}
}

func newHTTPClient(proxyURL string) (*http.Client, error) {
	tr := &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   15 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   15 * time.Second,
		ExpectContinueTimeout: 2 * time.Second,
		IdleConnTimeout:       60 * time.Second,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   16,
	}
	trimmed := strings.TrimSpace(proxyURL)
	if trimmed != "" {
		normalized := trimmed
		if strings.HasPrefix(strings.ToLower(normalized), "socks5h://") {
			normalized = "socks5://" + normalized[len("socks5h://"):]
		}
		parsed, err := url.Parse(normalized)
		if err != nil {
			return nil, fmt.Errorf("invalid proxy_url %q: %w", trimmed, err)
		}
		tr.Proxy = http.ProxyURL(parsed)
	}
	return &http.Client{Transport: tr}, nil
}

func newUUIDv4() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

type codexResponsesPayload struct {
	Model        string              `json:"model"`
	Instructions string              `json:"instructions"`
	Input        []codexInputMessage `json:"input"`
	Reasoning    *codexReasoningSpec `json:"reasoning,omitempty"`
	ServiceTier  string              `json:"service_tier,omitempty"`
	Store        bool                `json:"store"`
	Stream       bool                `json:"stream"`
}

type codexInputMessage struct {
	Type    string             `json:"type"`
	Role    string             `json:"role"`
	Content []codexInputPart   `json:"content"`
}

type codexInputPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type codexReasoningSpec struct {
	Effort  string `json:"effort"`
	Summary string `json:"summary,omitempty"`
}

func BuildCodexPayload(model, effort, instructions, prompt, serviceTier string) ([]byte, error) {
	p := codexResponsesPayload{
		Model:        strings.TrimSpace(model),
		Instructions: instructions,
		Input: []codexInputMessage{
			{
				Type: "message",
				Role: "user",
				Content: []codexInputPart{
					{Type: "input_text", Text: prompt},
				},
			},
		},
		ServiceTier: strings.TrimSpace(serviceTier),
		Store:       false,
		Stream:      true,
	}
	if eff := strings.TrimSpace(effort); eff != "" {
		spec := &codexReasoningSpec{Effort: eff}
		if eff != "none" {
			spec.Summary = "auto"
		}
		p.Reasoning = spec
	}
	return json.Marshal(p)
}

func (c *CodexClient) ProbeAccount(
	ctx context.Context,
	cfg Config,
	cred CodexCredential,
	model string,
	effort string,
	instructions string,
	prompt string,
	serviceTier string,
	proxyURL string,
	onProgress func(ProgressUpdate),
) ProbeAccountResult {
	started := time.Now().UTC()
	res := ProbeAccountResult{
		AuthIndex: cred.AuthIndex,
		ID:        cred.ID,
		Name:      cred.Name,
		Email:     cred.Email,
		PlanType:  cred.PlanType,
		AccountID: cred.AccountID,
		Health:    string(cred.Health),
		Status:    "running",
		StartedAt: started,
	}

	finish := func(status, errMsg string) ProbeAccountResult {
		res.Status = status
		res.Error = errMsg
		res.FinishedAt = time.Now().UTC()
		res.DurationMs = time.Since(started).Milliseconds()
		return res
	}

	if strings.TrimSpace(cred.AccessToken) == "" {
		return finish("failed", "凭证缺少 access_token，无法发送请求")
	}

	effectiveProxy := cfg.ProxyURL
	if proxyURL != "" {
		effectiveProxy = proxyURL
	}
	httpClient, err := newHTTPClient(effectiveProxy)
	if err != nil {
		return finish("failed", err.Error())
	}

	bodyBytes, err := BuildCodexPayload(model, effort, instructions, prompt, serviceTier)
	if err != nil {
		return finish("failed", fmt.Sprintf("构造请求体失败: %v", err))
	}

	endpoint := strings.TrimRight(cfg.UpstreamBaseURL, "/") + "/responses"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return finish("failed", fmt.Sprintf("创建 HTTP 请求失败: %v", err))
	}
	req.Header.Set("Authorization", "Bearer "+cred.AccessToken)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("User-Agent", cfg.UserAgent)
	req.Header.Set("Originator", cfg.Originator)
	if cred.AccountID != "" {
		req.Header.Set("Chatgpt-Account-Id", cred.AccountID)
	}
	req.Header["session_id"] = []string{newUUIDv4()}

	resp, err := httpClient.Do(req)
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return finish("cancelled", "任务已取消")
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return finish("failed", "请求超时（可在高级选项中调大超时时间）")
		}
		return finish("failed", fmt.Sprintf("网络请求失败: %v", err))
	}
	defer resp.Body.Close()

	res.HTTPStatus = resp.StatusCode
	res.ModelsETag = strings.TrimSpace(resp.Header.Get("X-Models-Etag"))
	res.RequestID = firstNonEmptyString(resp.Header.Get("X-Oai-Request-Id"), resp.Header.Get("X-Request-Id"))
	res.UpstreamPlanType = strings.TrimSpace(resp.Header.Get("X-Codex-Plan-Type"))
	res.ActiveLimit = strings.TrimSpace(resp.Header.Get("X-Codex-Active-Limit"))
	res.PrimaryUsedPercent = strings.TrimSpace(resp.Header.Get("X-Codex-Primary-Used-Percent"))
	res.SecondaryUsedPercent = strings.TrimSpace(resp.Header.Get("X-Codex-Secondary-Used-Percent"))

	if resp.StatusCode != http.StatusOK {
		rawErr, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		return finish("failed", formatUpstreamHTTPError(resp.StatusCode, rawErr))
	}

	parsed, errStream := ParseCodexSSEStream(resp.Body, started, func(upd ProgressUpdate) {
		if onProgress != nil {
			if upd.ModelsETag == "" {
				upd.ModelsETag = res.ModelsETag
			}
			if upd.RequestID == "" {
				upd.RequestID = res.RequestID
			}
			onProgress(upd)
		}
	})

	res.TTFTMs = parsed.TTFTMs
	res.ActualModel = parsed.ActualModel
	res.ActualEffort = parsed.ActualEffort
	res.ResponseID = parsed.ResponseID
	res.Reply = parsed.Reply
	res.ReasoningSummary = parsed.ReasoningSummary
	res.InputTokens = parsed.InputTokens
	res.OutputTokens = parsed.OutputTokens
	res.ReasoningTokens = parsed.ReasoningTokens
	res.TotalTokens = parsed.TotalTokens

	if errStream != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return finish("cancelled", "任务已取消")
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return finish("failed", "流式响应超时")
		}
		return finish("failed", errStream.Error())
	}
	return finish("succeeded", "")
}

type ParsedSSE struct {
	TTFTMs           int64
	ActualModel      string
	ActualEffort     string
	ResponseID       string
	Reply            string
	ReasoningSummary string
	InputTokens      int
	OutputTokens     int
	ReasoningTokens  int
	TotalTokens      int
}

type sseEnvelope struct {
	Type     string          `json:"type"`
	Delta    string          `json:"delta"`
	Text     string          `json:"text"`
	Message  string          `json:"message"`
	Error    *sseErrorDetail `json:"error"`
	Response *sseResponseObj `json:"response"`
}

type sseErrorDetail struct {
	Code    string `json:"code"`
	Type    string `json:"type"`
	Message string `json:"message"`
}

type sseResponseObj struct {
	ID                string                `json:"id"`
	Model             string                `json:"model"`
	Status            string                `json:"status"`
	Reasoning         *sseReasoningObj      `json:"reasoning"`
	Error             *sseErrorDetail       `json:"error"`
	IncompleteDetails *sseIncompleteDetails `json:"incomplete_details"`
	Usage             *sseUsageObj          `json:"usage"`
	Output            []sseOutputItem       `json:"output"`
}

type sseReasoningObj struct {
	Effort  string `json:"effort"`
	Summary string `json:"summary"`
}

type sseIncompleteDetails struct {
	Reason string `json:"reason"`
}

type sseUsageObj struct {
	InputTokens         int                    `json:"input_tokens"`
	OutputTokens        int                    `json:"output_tokens"`
	TotalTokens         int                    `json:"total_tokens"`
	OutputTokensDetails *sseOutputTokenDetails `json:"output_tokens_details"`
}

type sseOutputTokenDetails struct {
	ReasoningTokens int `json:"reasoning_tokens"`
}

type sseOutputItem struct {
	Type    string           `json:"type"`
	Content []sseContentPart `json:"content"`
	Summary []sseSummaryPart `json:"summary"`
}

type sseContentPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type sseSummaryPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// ParseCodexSSEStream reads a Codex Responses API SSE stream without line length limits.
func ParseCodexSSEStream(r io.Reader, started time.Time, onProgress func(ProgressUpdate)) (ParsedSSE, error) {
	reader := bufio.NewReaderSize(r, 32*1024)
	var (
		out              ParsedSSE
		replyBuf         strings.Builder
		reasoningBuf     strings.Builder
		lastNotify       time.Time
		hasFirstToken    bool
		currentStatus    = "running"
		sawTerminalEvent bool
		terminalErr      error
	)

	emit := func(force bool) {
		if onProgress == nil {
			return
		}
		now := time.Now()
		if !force && !lastNotify.IsZero() && now.Sub(lastNotify) < 180*time.Millisecond {
			return
		}
		lastNotify = now
		onProgress(ProgressUpdate{
			Status:           currentStatus,
			TTFTMs:           out.TTFTMs,
			Reply:            replyBuf.String(),
			ReasoningSummary: reasoningBuf.String(),
			ActualModel:      out.ActualModel,
			ActualEffort:     out.ActualEffort,
			ResponseID:       out.ResponseID,
		})
	}

	var dataLines []string
	processEvent := func() {
		if len(dataLines) == 0 {
			return
		}
		payload := strings.TrimSpace(strings.Join(dataLines, "\n"))
		dataLines = dataLines[:0]
		if payload == "" || payload == "[DONE]" {
			return
		}
		var ev sseEnvelope
		if err := json.Unmarshal([]byte(payload), &ev); err != nil {
			return
		}
		switch ev.Type {
		case "response.created", "response.in_progress":
			if ev.Response != nil {
				if ev.Response.ID != "" {
					out.ResponseID = ev.Response.ID
				}
				if ev.Response.Model != "" {
					out.ActualModel = ev.Response.Model
				}
				if ev.Response.Reasoning != nil && ev.Response.Reasoning.Effort != "" {
					out.ActualEffort = ev.Response.Reasoning.Effort
				}
				emit(true)
			}
		case "response.reasoning_summary_text.delta":
			if ev.Delta != "" {
				if !hasFirstToken {
					hasFirstToken = true
					out.TTFTMs = time.Since(started).Milliseconds()
				}
				reasoningBuf.WriteString(ev.Delta)
				phaseChanged := currentStatus != "thinking"
				currentStatus = "thinking"
				emit(phaseChanged)
			}
		case "response.reasoning_summary_part.done":
			if reasoningBuf.Len() > 0 && !strings.HasSuffix(reasoningBuf.String(), "\n\n") {
				reasoningBuf.WriteString("\n\n")
			}
		case "response.output_text.delta":
			if ev.Delta != "" {
				if !hasFirstToken {
					hasFirstToken = true
					out.TTFTMs = time.Since(started).Milliseconds()
				}
				replyBuf.WriteString(ev.Delta)
				phaseChanged := currentStatus != "streaming"
				currentStatus = "streaming"
				emit(phaseChanged)
			}
		case "response.output_text.done":
			if replyBuf.Len() == 0 && ev.Text != "" {
				if !hasFirstToken {
					hasFirstToken = true
					out.TTFTMs = time.Since(started).Milliseconds()
				}
				replyBuf.WriteString(ev.Text)
				currentStatus = "streaming"
				emit(true)
			}
		case "response.completed":
			sawTerminalEvent = true
			if ev.Response != nil {
				if ev.Response.ID != "" {
					out.ResponseID = ev.Response.ID
				}
				if ev.Response.Model != "" {
					out.ActualModel = ev.Response.Model
				}
				if ev.Response.Reasoning != nil && ev.Response.Reasoning.Effort != "" {
					out.ActualEffort = ev.Response.Reasoning.Effort
				}
				if ev.Response.Usage != nil {
					out.InputTokens = ev.Response.Usage.InputTokens
					out.OutputTokens = ev.Response.Usage.OutputTokens
					out.TotalTokens = ev.Response.Usage.TotalTokens
					if ev.Response.Usage.OutputTokensDetails != nil {
						out.ReasoningTokens = ev.Response.Usage.OutputTokensDetails.ReasoningTokens
					}
				}
				if replyBuf.Len() == 0 {
					replyBuf.WriteString(extractOutputText(ev.Response.Output))
				}
				if reasoningBuf.Len() == 0 {
					reasoningBuf.WriteString(extractReasoningSummary(ev.Response.Output))
				}
			}
		case "response.incomplete":
			sawTerminalEvent = true
			if ev.Response != nil {
				if ev.Response.Model != "" {
					out.ActualModel = ev.Response.Model
				}
				if ev.Response.Usage != nil {
					out.InputTokens = ev.Response.Usage.InputTokens
					out.OutputTokens = ev.Response.Usage.OutputTokens
					out.TotalTokens = ev.Response.Usage.TotalTokens
					if ev.Response.Usage.OutputTokensDetails != nil {
						out.ReasoningTokens = ev.Response.Usage.OutputTokensDetails.ReasoningTokens
					}
				}
				if replyBuf.Len() == 0 {
					replyBuf.WriteString(extractOutputText(ev.Response.Output))
				}
				if reasoningBuf.Len() == 0 {
					reasoningBuf.WriteString(extractReasoningSummary(ev.Response.Output))
				}
				reason := "unknown"
				if ev.Response.IncompleteDetails != nil && ev.Response.IncompleteDetails.Reason != "" {
					reason = ev.Response.IncompleteDetails.Reason
				}
				if strings.TrimSpace(replyBuf.String()) == "" {
					terminalErr = fmt.Errorf("上游返回 incomplete (%s) 且无输出内容", reason)
				}
			}
		case "response.failed":
			sawTerminalEvent = true
			msg := "上游返回 response.failed"
			if ev.Response != nil && ev.Response.Error != nil && ev.Response.Error.Message != "" {
				msg = ev.Response.Error.Message
				if ev.Response.Error.Code != "" {
					msg = ev.Response.Error.Code + ": " + msg
				}
			}
			terminalErr = errors.New(msg)
		case "error":
			sawTerminalEvent = true
			msg := strings.TrimSpace(ev.Message)
			if ev.Error != nil && ev.Error.Message != "" {
				msg = ev.Error.Message
				if ev.Error.Code != "" {
					msg = ev.Error.Code + ": " + msg
				}
			}
			if msg == "" {
				msg = "上游返回流错误事件"
			}
			terminalErr = errors.New(msg)
		}
	}

	for {
		line, err := reader.ReadString('\n')
		if len(line) > 0 {
			trimmed := strings.TrimRight(line, "\r\n")
			if trimmed == "" {
				processEvent()
			} else if strings.HasPrefix(trimmed, "data:") {
				dataLines = append(dataLines, strings.TrimSpace(trimmed[len("data:"):]))
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				processEvent()
				break
			}
			out.Reply = strings.TrimSpace(replyBuf.String())
			out.ReasoningSummary = strings.TrimSpace(reasoningBuf.String())
			return out, fmt.Errorf("读取流响应失败: %w", err)
		}
	}

	out.Reply = strings.TrimSpace(replyBuf.String())
	out.ReasoningSummary = strings.TrimSpace(reasoningBuf.String())
	if terminalErr != nil {
		return out, terminalErr
	}
	if !sawTerminalEvent && out.Reply == "" {
		return out, fmt.Errorf("上游流提前结束且未收到完整回复")
	}
	return out, nil
}

func extractOutputText(items []sseOutputItem) string {
	var parts []string
	for _, it := range items {
		if it.Type != "message" && it.Type != "" {
			continue
		}
		for _, c := range it.Content {
			if c.Text != "" {
				parts = append(parts, c.Text)
			}
		}
	}
	return strings.Join(parts, "\n")
}

func extractReasoningSummary(items []sseOutputItem) string {
	var parts []string
	for _, it := range items {
		if it.Type != "reasoning" {
			continue
		}
		for _, s := range it.Summary {
			if strings.TrimSpace(s.Text) != "" {
				parts = append(parts, strings.TrimSpace(s.Text))
			}
		}
	}
	return strings.Join(parts, "\n\n")
}

func formatUpstreamHTTPError(status int, body []byte) string {
	detail := strings.TrimSpace(string(body))
	var parsed struct {
		Detail any `json:"detail"`
		Error  *struct {
			Message string `json:"message"`
			Type    string `json:"type"`
			Code    string `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &parsed) == nil {
		if parsed.Error != nil && strings.TrimSpace(parsed.Error.Message) != "" {
			detail = strings.TrimSpace(parsed.Error.Message)
			if parsed.Error.Code != "" {
				detail = parsed.Error.Code + ": " + detail
			}
		} else if s, ok := parsed.Detail.(string); ok && strings.TrimSpace(s) != "" {
			detail = strings.TrimSpace(s)
		} else if m, ok := parsed.Detail.(map[string]any); ok {
			if msg := firstNonEmptyString(m["message"], m["error"]); msg != "" {
				detail = msg
			}
		}
	}
	if len(detail) > 360 {
		detail = detail[:360] + "…"
	}
	hint := ""
	switch status {
	case http.StatusUnauthorized:
		hint = "Token 已失效或需重登"
	case http.StatusForbidden:
		hint = "账号无权访问该模型或风控拦截"
	case http.StatusNotFound:
		hint = "模型不存在或未对该账号开放"
	case http.StatusTooManyRequests:
		hint = "触发限流或额度已耗尽"
	}
	if hint != "" && detail != "" {
		return fmt.Sprintf("HTTP %d（%s）: %s", status, hint, detail)
	}
	if hint != "" {
		return fmt.Sprintf("HTTP %d（%s）", status, hint)
	}
	if detail != "" {
		return fmt.Sprintf("HTTP %d: %s", status, detail)
	}
	return fmt.Sprintf("HTTP %d", status)
}

func (c *CodexClient) FetchAccountModels(ctx context.Context, cfg Config, cred CodexCredential, proxyURL string) AccountModelsResult {
	started := time.Now().UTC()
	res := AccountModelsResult{
		AuthIndex: cred.AuthIndex,
		Name:      cred.Name,
		Email:     cred.Email,
		PlanType:  cred.PlanType,
		Status:    "failed",
	}
	if strings.TrimSpace(cred.AccessToken) == "" {
		res.Error = "凭证缺少 access_token"
		res.DurationMs = time.Since(started).Milliseconds()
		return res
	}
	effectiveProxy := cfg.ProxyURL
	if proxyURL != "" {
		effectiveProxy = proxyURL
	}
	httpClient, err := newHTTPClient(effectiveProxy)
	if err != nil {
		res.Error = err.Error()
		res.DurationMs = time.Since(started).Milliseconds()
		return res
	}

	endpoint := fmt.Sprintf("%s/models?client_version=%s",
		strings.TrimRight(cfg.UpstreamBaseURL, "/"),
		url.QueryEscape(cfg.ClientVersion),
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		res.Error = err.Error()
		res.DurationMs = time.Since(started).Milliseconds()
		return res
	}
	req.Header.Set("Authorization", "Bearer "+cred.AccessToken)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", cfg.UserAgent)
	req.Header.Set("Originator", cfg.Originator)
	if cred.AccountID != "" {
		req.Header.Set("Chatgpt-Account-Id", cred.AccountID)
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		res.Error = fmt.Sprintf("网络请求失败: %v", err)
		res.DurationMs = time.Since(started).Milliseconds()
		return res
	}
	defer resp.Body.Close()

	res.HTTPStatus = resp.StatusCode
	res.ModelsETag = strings.TrimSpace(resp.Header.Get("X-Models-Etag"))
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if err != nil {
		res.Error = fmt.Sprintf("读取响应失败: %v", err)
		res.DurationMs = time.Since(started).Milliseconds()
		return res
	}
	if resp.StatusCode != http.StatusOK {
		res.Error = formatUpstreamHTTPError(resp.StatusCode, raw)
		res.DurationMs = time.Since(started).Milliseconds()
		return res
	}

	models, err := parseUpstreamModels(raw)
	if err != nil {
		res.Error = fmt.Sprintf("解析模型列表失败: %v", err)
		res.DurationMs = time.Since(started).Milliseconds()
		return res
	}
	res.Status = "succeeded"
	res.Models = models
	res.DurationMs = time.Since(started).Milliseconds()
	return res
}

func parseUpstreamModels(raw []byte) ([]UpstreamModelInfo, error) {
	var wrapper struct {
		Models []struct {
			Slug                     string `json:"slug"`
			ID                       string `json:"id"`
			DisplayName              string `json:"display_name"`
			DefaultReasoningLevel    string `json:"default_reasoning_level"`
			SupportedReasoningLevels []any  `json:"supported_reasoning_levels"`
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &wrapper); err != nil {
		return nil, err
	}
	out := make([]UpstreamModelInfo, 0, len(wrapper.Models))
	for _, m := range wrapper.Models {
		slug := strings.TrimSpace(m.Slug)
		if slug == "" {
			slug = strings.TrimSpace(m.ID)
		}
		if slug == "" {
			continue
		}
		effs := make([]string, 0, len(m.SupportedReasoningLevels))
		for _, item := range m.SupportedReasoningLevels {
			switch v := item.(type) {
			case string:
				if s := strings.TrimSpace(v); s != "" {
					effs = append(effs, s)
				}
			case map[string]any:
				if s := firstNonEmptyString(v["effort"], v["level"]); s != "" {
					effs = append(effs, s)
				}
			}
		}
		out = append(out, UpstreamModelInfo{
			Slug:          slug,
			DisplayName:   strings.TrimSpace(m.DisplayName),
			DefaultEffort: strings.TrimSpace(m.DefaultReasoningLevel),
			Efforts:       effs,
		})
	}
	return out, nil
}
