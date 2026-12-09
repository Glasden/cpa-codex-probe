package plugin

import (
	"encoding/json"
	"fmt"
	"strings"
)

type hostAuthListResponse struct {
	Files []HostAuthFileEntry `json:"files"`
}

type hostAuthGetResponse struct {
	AuthIndex string          `json:"auth_index"`
	Name      string          `json:"name,omitempty"`
	Path      string          `json:"path,omitempty"`
	JSON      json.RawMessage `json:"json"`
}

type hostAuthModelsResponse struct {
	Credentials []HostAuthModels `json:"credentials"`
}

func (a *App) listHostAuthFiles() ([]HostAuthFileEntry, error) {
	if a.hostCaller == nil {
		return nil, fmt.Errorf("host caller unavailable")
	}
	raw, err := a.hostCaller(hostAuthList, map[string]any{})
	if err != nil {
		return nil, fmt.Errorf("list host auth files: %w", err)
	}
	var resp hostAuthListResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("parse host auth files: %w", err)
	}
	return resp.Files, nil
}

func (a *App) getHostAuthFile(authIndex string) (string, map[string]any, error) {
	if a.hostCaller == nil {
		return "", nil, fmt.Errorf("host caller unavailable")
	}
	raw, err := a.hostCaller(hostAuthGet, map[string]string{"auth_index": authIndex})
	if err != nil {
		return "", nil, fmt.Errorf("read auth file %s: %w", authIndex, err)
	}
	var resp hostAuthGetResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return "", nil, fmt.Errorf("parse auth file response: %w", err)
	}
	data := make(map[string]any)
	if len(resp.JSON) > 0 {
		if err := json.Unmarshal(resp.JSON, &data); err != nil {
			return "", nil, fmt.Errorf("parse auth JSON: %w", err)
		}
	}
	return strings.TrimSpace(resp.Name), data, nil
}

func (a *App) listHostAuthModels() (map[string][]string, error) {
	if a.hostCaller == nil {
		return nil, fmt.Errorf("host caller unavailable")
	}
	raw, err := a.hostCaller(hostAuthModels, map[string]any{})
	if err != nil {
		return nil, fmt.Errorf("list host auth models: %w", err)
	}
	var resp hostAuthModelsResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("parse host auth models: %w", err)
	}
	out := make(map[string][]string, len(resp.Credentials))
	for _, cred := range resp.Credentials {
		if !strings.EqualFold(strings.TrimSpace(cred.Provider), "codex") {
			continue
		}
		if strings.TrimSpace(cred.AuthIndex) == "" {
			continue
		}
		out[cred.AuthIndex] = append([]string(nil), cred.Models...)
	}
	return out, nil
}

func (a *App) emitHostLog(level, message string, fields map[string]any) {
	if a.hostCaller == nil {
		return
	}
	req := map[string]any{
		"level":   level,
		"message": "[cpa-codex-probe] " + message,
	}
	if len(fields) > 0 {
		req["fields"] = fields
	}
	_, _ = a.hostCaller(hostLog, req)
}
