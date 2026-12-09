package plugin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

const (
	managementBase = "/v0/management/plugins/" + PluginID
	resourceBase   = "/v0/resource/plugins/" + PluginID
	resourceUIPath = "/ui"
)

const (
	routeStatus      = "/status"
	routeRuns        = "/runs"
	routeRunsCurrent = "/runs/current"
	routeRunsRetry   = "/runs/retry"
	routeRunsCancel  = "/runs/cancel"
	routeFetchModels = "/fetch-models"
	routePresets     = "/presets"
	routeSettings    = "/settings"
)

type managementEndpoint struct {
	method      string
	path        string
	description string
	handle      func(*App, ManagementRequest) ManagementResponse
}

var managementEndpoints = []managementEndpoint{
	{http.MethodGet, routeStatus, "Get Codex accounts, models catalog, active run, history, presets, and settings", (*App).handleStatus},
	{http.MethodGet, routeRunsCurrent, "Poll lightweight active probe run snapshot", (*App).handleCurrentRun},
	{http.MethodPost, routeRuns, "Start a batch message probe across Codex credentials", (*App).handleStartRun},
	{http.MethodPost, routeRunsRetry, "Retry failed or selected accounts within an existing probe run", (*App).handleRetryRun},
	{http.MethodPost, routeRunsCancel, "Cancel the currently running probe batch", (*App).handleCancelRun},
	{http.MethodDelete, routeRuns, "Delete a probe run by id or clear all history", (*App).handleDeleteRun},
	{http.MethodPost, routeFetchModels, "Fetch upstream /backend-api/codex/models per account to compare slugs and ETags", (*App).handleFetchModels},
	{http.MethodPost, routePresets, "Create or update a saved prompt preset", (*App).handleUpsertPreset},
	{http.MethodDelete, routePresets, "Delete a saved prompt preset by id", (*App).handleDeletePreset},
	{http.MethodPost, routeSettings, "Update runtime probe settings", (*App).handleUpdateSettings},
}

func managementRegistration() ManagementRegistrationResponse {
	reg := ManagementRegistrationResponse{
		Routes: make([]ManagementRoute, 0, len(managementEndpoints)),
		Resources: []ResourceRoute{
			{
				Path:        resourceBase + resourceUIPath,
				Menu:        MenuLabel,
				Description: MenuDescription,
			},
		},
	}
	for _, ep := range managementEndpoints {
		reg.Routes = append(reg.Routes, ManagementRoute{
			Method:      ep.method,
			Path:        managementBase + ep.path,
			Description: ep.description,
		})
	}
	return reg
}

func (a *App) handleManagement(raw []byte) ([]byte, error) {
	var req ManagementRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, fmt.Errorf("parse management request: %w", err)
	}
	path := strings.TrimRight(req.Path, "/")
	if path == "" {
		path = req.Path
	}

	if req.Method == http.MethodGet && (path == resourceBase+resourceUIPath || path == resourceUIPath) {
		return OKEnvelope(ManagementResponse{
			StatusCode: http.StatusOK,
			Headers: http.Header{
				"Content-Type":           []string{"text/html; charset=utf-8"},
				"Cache-Control":          []string{"private, no-store"},
				"Pragma":                 []string{"no-cache"},
				"Referrer-Policy":        []string{"no-referrer"},
				"X-Content-Type-Options": []string{"nosniff"},
				"Content-Security-Policy": []string{
					"default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; img-src data:; base-uri 'none'; form-action 'none'; frame-ancestors 'self'",
				},
			},
			Body: uiHTML,
		})
	}

	if strings.HasPrefix(path, managementBase+"/") {
		suffix := strings.TrimPrefix(path, managementBase)
		for _, ep := range managementEndpoints {
			if req.Method == ep.method && suffix == ep.path {
				return OKEnvelope(ep.handle(a, req))
			}
		}
	}
	return OKEnvelope(jsonError(http.StatusNotFound, "not_found", "route not found: "+req.Method+" "+req.Path))
}

func (a *App) handleStatus(_ ManagementRequest) ManagementResponse {
	cfg := a.effectiveConfig()
	accounts, _, models, errAccounts := a.collectCodexAccounts()

	summary := map[string]int{
		"total":        len(accounts),
		"active":       0,
		"cooling":      0,
		"needs_reauth": 0,
		"disabled":     0,
		"deactivated":  0,
	}
	for _, acc := range accounts {
		summary[string(acc.Health)]++
	}
	if len(models) == 0 {
		models = append([]string(nil), FallbackCodexModels...)
	}

	payload := map[string]any{
		"ok": true,
		"plugin": map[string]any{
			"id":      PluginID,
			"version": Version,
			"enabled": cfg.Enabled,
		},
		"settings":          cfg,
		"summary":           summary,
		"accounts":          accounts,
		"models":            models,
		"reasoning_efforts": ValidReasoningEfforts,
		"active_run":        a.ActiveRunSnapshot(),
		"runs":              a.store.ListRuns(),
		"models_scan":       a.store.GetModelsScan(),
		"presets":           a.store.ListPresets(),
	}
	if errAccounts != nil {
		payload["host_error"] = errAccounts.Error()
	}
	return jsonResponse(http.StatusOK, payload)
}

func (a *App) handleCurrentRun(_ ManagementRequest) ManagementResponse {
	cur := a.ActiveRunSnapshot()
	return jsonResponse(http.StatusOK, map[string]any{
		"ok":         true,
		"running":    cur != nil && cur.Status == "running",
		"active_run": cur,
	})
}

func (a *App) handleStartRun(req ManagementRequest) ManagementResponse {
	var body ProbeRequest
	if err := json.Unmarshal(req.Body, &body); err != nil {
		return jsonError(http.StatusBadRequest, "invalid_json", "请求体不是合法 JSON")
	}
	run, err := a.StartProbeRun(body)
	if err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "已有群发测试正在执行") {
			status = http.StatusConflict
		}
		return jsonError(status, "start_run_failed", err.Error())
	}
	return jsonResponse(http.StatusOK, map[string]any{
		"ok":  true,
		"run": run,
	})
}

func (a *App) handleRetryRun(req ManagementRequest) ManagementResponse {
	var body struct {
		RunID       string   `json:"run_id"`
		AuthIndexes []string `json:"auth_indexes"`
	}
	if err := json.Unmarshal(req.Body, &body); err != nil {
		return jsonError(http.StatusBadRequest, "invalid_json", "请求体不是合法 JSON")
	}
	run, err := a.RetryProbeRun(body.RunID, body.AuthIndexes)
	if err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "正在执行") {
			status = http.StatusConflict
		}
		return jsonError(status, "retry_run_failed", err.Error())
	}
	return jsonResponse(http.StatusOK, map[string]any{
		"ok":  true,
		"run": run,
	})
}

func (a *App) handleCancelRun(_ ManagementRequest) ManagementResponse {
	cancelled := a.CancelActiveRun()
	return jsonResponse(http.StatusOK, map[string]any{
		"ok":        true,
		"cancelled": cancelled,
	})
}

func (a *App) handleDeleteRun(req ManagementRequest) ManagementResponse {
	id := strings.TrimSpace(req.Query.Get("id"))
	if id == "" && len(req.Body) > 0 {
		var body struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(req.Body, &body) == nil {
			id = strings.TrimSpace(body.ID)
		}
	}
	deleted, err := a.store.DeleteRun(id)
	if err != nil {
		return jsonError(http.StatusInternalServerError, "delete_failed", err.Error())
	}
	return jsonResponse(http.StatusOK, map[string]any{
		"ok":      true,
		"deleted": deleted,
		"runs":    a.store.ListRuns(),
	})
}

func (a *App) handleFetchModels(req ManagementRequest) ManagementResponse {
	var body struct {
		AuthIndexes    []string `json:"auth_indexes"`
		ProxyURL       string   `json:"proxy_url"`
		IncludeCooling bool     `json:"include_cooling"`
	}
	if len(req.Body) > 0 {
		if err := json.Unmarshal(req.Body, &body); err != nil {
			return jsonError(http.StatusBadRequest, "invalid_json", "请求体不是合法 JSON")
		}
	}
	snap, err := a.ScanUpstreamModels(body.AuthIndexes, body.ProxyURL, body.IncludeCooling)
	if err != nil {
		return jsonError(http.StatusBadRequest, "scan_failed", err.Error())
	}
	return jsonResponse(http.StatusOK, map[string]any{
		"ok":          true,
		"models_scan": snap,
	})
}

func (a *App) handleUpsertPreset(req ManagementRequest) ManagementResponse {
	var body PromptPreset
	if err := json.Unmarshal(req.Body, &body); err != nil {
		return jsonError(http.StatusBadRequest, "invalid_json", "请求体不是合法 JSON")
	}
	saved, err := a.store.UpsertPreset(body)
	if err != nil {
		return jsonError(http.StatusBadRequest, "preset_failed", err.Error())
	}
	return jsonResponse(http.StatusOK, map[string]any{
		"ok":      true,
		"preset":  saved,
		"presets": a.store.ListPresets(),
	})
}

func (a *App) handleDeletePreset(req ManagementRequest) ManagementResponse {
	id := strings.TrimSpace(req.Query.Get("id"))
	if id == "" && len(req.Body) > 0 {
		var body struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(req.Body, &body) == nil {
			id = strings.TrimSpace(body.ID)
		}
	}
	if id == "" {
		return jsonError(http.StatusBadRequest, "missing_id", "请指定要删除的预设 ID")
	}
	deleted, err := a.store.DeletePreset(id)
	if err != nil {
		return jsonError(http.StatusInternalServerError, "delete_failed", err.Error())
	}
	return jsonResponse(http.StatusOK, map[string]any{
		"ok":      true,
		"deleted": deleted,
		"presets": a.store.ListPresets(),
	})
}

func (a *App) handleUpdateSettings(req ManagementRequest) ManagementResponse {
	var patch RuntimeOverrides
	if err := json.Unmarshal(req.Body, &patch); err != nil {
		return jsonError(http.StatusBadRequest, "invalid_json", "设置内容不是合法 JSON")
	}
	if err := a.store.UpdateOverrides(patch); err != nil {
		return jsonError(http.StatusInternalServerError, "save_failed", err.Error())
	}
	return jsonResponse(http.StatusOK, map[string]any{
		"ok":       true,
		"settings": a.effectiveConfig(),
	})
}

func jsonResponse(status int, payload any) ManagementResponse {
	body, _ := json.Marshal(payload)
	return ManagementResponse{
		StatusCode: status,
		Headers: http.Header{
			"Content-Type":  []string{"application/json; charset=utf-8"},
			"Cache-Control": []string{"no-store"},
		},
		Body: body,
	}
}

func jsonError(status int, code, message string) ManagementResponse {
	return jsonResponse(status, map[string]any{
		"ok":      false,
		"code":    code,
		"message": message,
	})
}
