package plugin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestBuildCodexPayload(t *testing.T) {
	raw, err := BuildCodexPayload("gpt-6-astra", "high", "Be concise.", "Hello?", "priority")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if doc["model"] != "gpt-6-astra" || doc["service_tier"] != "priority" || doc["store"] != false || doc["stream"] != true {
		t.Fatalf("unexpected payload fields: %v", doc)
	}
	rsn, ok := doc["reasoning"].(map[string]any)
	if !ok || rsn["effort"] != "high" || rsn["summary"] != "auto" {
		t.Fatalf("expected reasoning effort=high summary=auto, got %#v", doc["reasoning"])
	}

	rawNone, err := BuildCodexPayload("gpt-5.6-luna", "none", "Be concise.", "Hi", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var docNone map[string]any
	_ = json.Unmarshal(rawNone, &docNone)
	rsnNone, ok := docNone["reasoning"].(map[string]any)
	if !ok || rsnNone["effort"] != "none" {
		t.Fatalf("expected effort=none, got %#v", docNone["reasoning"])
	}
	if _, hasSummary := rsnNone["summary"]; hasSummary {
		t.Fatalf("expected no summary when effort=none, got %#v", rsnNone)
	}

	rawDef, err := BuildCodexPayload("gpt-5.6-luna", "", "Be concise.", "Hi", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var docDef map[string]any
	_ = json.Unmarshal(rawDef, &docDef)
	if _, hasRsn := docDef["reasoning"]; hasRsn {
		t.Fatalf("expected reasoning omitted for default effort, got %#v", docDef["reasoning"])
	}
}

func TestParseCodexSSEStreamAndLongLine(t *testing.T) {
	bigPadding := strings.Repeat("x", 96*1024) // > 64KB bufio.Scanner limit
	stream := strings.Join([]string{
		`event: response.created`,
		`data: {"type":"response.created","response":{"id":"resp_123","model":"gpt-6.2-astra-preview","reasoning":{"effort":"xhigh"}}}`,
		``,
		`event: response.reasoning_summary_text.delta`,
		`data: {"type":"response.reasoning_summary_text.delta","delta":"Checking cutoff..."}`,
		``,
		`event: response.output_text.delta`,
		`data: {"type":"response.output_text.delta","delta":"October "}`,
		``,
		`event: response.output_text.delta`,
		`data: {"type":"response.output_text.delta","delta":"2026."}`,
		``,
		`event: response.completed`,
		fmt.Sprintf(`data: {"type":"response.completed","response":{"id":"resp_123","model":"gpt-6.2-astra-preview","reasoning":{"effort":"xhigh"},"usage":{"input_tokens":20,"output_tokens":15,"total_tokens":35,"output_tokens_details":{"reasoning_tokens":9}},"extra":"%s"}}`, bigPadding),
		``,
	}, "\n")

	var sawThinking, sawStreaming bool
	parsed, err := ParseCodexSSEStream(strings.NewReader(stream), time.Now(), func(u ProgressUpdate) {
		if u.Status == "thinking" {
			sawThinking = true
		}
		if u.Status == "streaming" {
			sawStreaming = true
		}
	})
	if err != nil {
		t.Fatalf("unexpected stream error: %v", err)
	}
	if parsed.Reply != "October 2026." {
		t.Fatalf("got reply %q", parsed.Reply)
	}
	if parsed.ReasoningSummary != "Checking cutoff..." {
		t.Fatalf("got reasoning %q", parsed.ReasoningSummary)
	}
	if parsed.ActualModel != "gpt-6.2-astra-preview" || parsed.ActualEffort != "xhigh" {
		t.Fatalf("unexpected model/effort: %+v", parsed)
	}
	if parsed.InputTokens != 20 || parsed.OutputTokens != 15 || parsed.ReasoningTokens != 9 || parsed.TotalTokens != 35 {
		t.Fatalf("unexpected usage: %+v", parsed)
	}
	if !sawThinking && !sawStreaming {
		t.Fatalf("expected progress callbacks")
	}
}

func TestEndToEndBatchProbeAndModelsScan(t *testing.T) {
	var failOnce atomic.Bool
	failOnce.Store(true)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		accID := r.Header.Get("Chatgpt-Account-Id")
		if r.URL.Path == "/models" {
			if accID == "acc-beta" {
				w.Header().Set("X-Models-Etag", `W/"beta-etag"`)
				_, _ = w.Write([]byte(`{"models":[{"slug":"gpt-6-astra","supported_reasoning_levels":[{"effort":"low"},{"effort":"high"}]},{"slug":"gpt-6.3-secret","supported_reasoning_levels":[{"effort":"high"}]}]}`))
				return
			}
			w.Header().Set("X-Models-Etag", `W/"std-etag"`)
			_, _ = w.Write([]byte(`{"models":[{"slug":"gpt-6-astra","supported_reasoning_levels":[{"effort":"low"},{"effort":"high"}]}]}`))
			return
		}
		if r.URL.Path == "/responses" {
			if r.Header.Get("Version") != "" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"code":"model_not_found","message":"unexpected Version header"}}`))
				return
			}
			if accID == "acc-beta" && failOnce.CompareAndSwap(true, false) {
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"error":{"code":"rate_limit_exceeded","message":"try again"}}`))
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			if accID == "acc-beta" {
				w.Header().Set("X-Models-Etag", `W/"beta-etag"`)
				w.Header().Set("X-Codex-Plan-Type", "team")
				_, _ = fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"Cutoff: Nov 2026\"}\n\n")
				_, _ = fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"r2\",\"model\":\"gpt-6.3-secret\",\"reasoning\":{\"effort\":\"high\"},\"usage\":{\"input_tokens\":10,\"output_tokens\":8,\"total_tokens\":18}}}\n\n")
				return
			}
			w.Header().Set("X-Models-Etag", `W/"std-etag"`)
			w.Header().Set("X-Codex-Plan-Type", "team")
			_, _ = fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"Cutoff: Jun 2026\"}\n\n")
			_, _ = fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"r1\",\"model\":\"gpt-6-astra\",\"reasoning\":{\"effort\":\"high\"},\"usage\":{\"input_tokens\":10,\"output_tokens\":7,\"total_tokens\":17}}}\n\n")
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	app := NewApp()
	app.SetHostCaller(func(method string, payload any) (json.RawMessage, error) {
		switch method {
		case hostAuthList:
			return json.Marshal(hostAuthListResponse{
				Files: []HostAuthFileEntry{
					{ID: "f1", AuthIndex: "a1", Name: "alpha.json", Provider: "codex", Type: "codex", Email: "alpha@example.com", Status: "active"},
					{ID: "f2", AuthIndex: "a2", Name: "beta.json", Provider: "codex", Type: "codex", Email: "beta@example.com", Status: "active"},
					{ID: "f3", AuthIndex: "c1", Name: "claude.json", Provider: "claude", Type: "claude", Email: "claude@example.com", Status: "active"},
				},
			})
		case hostAuthGet:
			m := payload.(map[string]string)
			if m["auth_index"] == "a1" {
				return json.Marshal(hostAuthGetResponse{
					AuthIndex: "a1", Name: "alpha.json",
					JSON: json.RawMessage(`{"access_token":"tok1","account_id":"acc-alpha","plan_type":"team"}`),
				})
			}
			return json.Marshal(hostAuthGetResponse{
				AuthIndex: "a2", Name: "beta.json",
				JSON: json.RawMessage(`{"access_token":"tok2","account_id":"acc-beta","plan_type":"team"}`),
			})
		case hostAuthModels:
			return json.Marshal(hostAuthModelsResponse{
				Credentials: []HostAuthModels{
					{ID: "f1", AuthIndex: "a1", Provider: "codex", Models: []string{"gpt-6-astra", "gpt-5.6-luna"}},
				},
			})
		case hostLog:
			return json.RawMessage(`{}`), nil
		default:
			return nil, fmt.Errorf("unexpected host method %s", method)
		}
	})

	statePath := filepath.Join(t.TempDir(), "probe-state.json")
	cfgYAML := fmt.Sprintf("enabled: true\nproxy_url: \"\"\nupstream_base_url: %q\nstate_file: %q\nconcurrency: 2\ntimeout_seconds: 30\n", srv.URL, statePath)
	regReq, _ := json.Marshal(LifecycleRequest{ConfigYAML: []byte(cfgYAML)})
	if _, err := app.HandleMethod(MethodPluginRegister, regReq); err != nil {
		t.Fatalf("register failed: %v", err)
	}

	// Start batch probe
	run, err := app.StartProbeRun(ProbeRequest{
		Model:           "gpt-6-astra",
		ReasoningEffort: "high",
		Prompt:          "What is your cutoff?",
	})
	if err != nil {
		t.Fatalf("start run failed: %v", err)
	}
	if run.Total != 2 {
		t.Fatalf("expected 2 codex targets, got %d", run.Total)
	}

	// Wait for completion
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		cur := app.ActiveRunSnapshot()
		if cur != nil && cur.Status != "running" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	finished := app.ActiveRunSnapshot()
	if finished.Succeeded != 1 || finished.Failed != 1 {
		t.Fatalf("expected 1 ok + 1 fail, got %+v", finished)
	}

	// Retry failed account
	if _, err := app.RetryProbeRun(finished.ID, nil); err != nil {
		t.Fatalf("retry failed: %v", err)
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		cur := app.ActiveRunSnapshot()
		if cur != nil && cur.Status != "running" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	retried := app.ActiveRunSnapshot()
	if retried.Succeeded != 2 || retried.Failed != 0 {
		t.Fatalf("expected 2 ok after retry, got %+v", retried)
	}
	if retried.Results[0].Reply != "Cutoff: Jun 2026" || retried.Results[1].Reply != "Cutoff: Nov 2026" {
		t.Fatalf("unexpected replies: %+v", retried.Results)
	}
	if retried.Results[1].ActualModel != "gpt-6.3-secret" {
		t.Fatalf("expected divergent actual_model, got %+v", retried.Results[1])
	}

	// Scan upstream models
	snap, err := app.ScanUpstreamModels(nil, "", false)
	if err != nil {
		t.Fatalf("scan models failed: %v", err)
	}
	if snap.Succeeded != 2 || len(snap.Results[1].Models) != 2 {
		t.Fatalf("unexpected scan snapshot: %+v", snap)
	}
}
