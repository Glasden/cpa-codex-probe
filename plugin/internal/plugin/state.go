package plugin

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

type RuntimeOverrides struct {
	ProxyURL            *string `json:"proxy_url,omitempty"`
	UpstreamBaseURL     *string `json:"upstream_base_url,omitempty"`
	ClientVersion       *string `json:"client_version,omitempty"`
	Originator          *string `json:"originator,omitempty"`
	UserAgent           *string `json:"user_agent,omitempty"`
	DefaultInstructions *string `json:"default_instructions,omitempty"`
	Concurrency         *int    `json:"concurrency,omitempty"`
	TimeoutSeconds      *int    `json:"timeout_seconds,omitempty"`
}

type PersistedState struct {
	Version    int                 `json:"version"`
	Overrides  RuntimeOverrides    `json:"overrides,omitempty"`
	Presets    []PromptPreset      `json:"presets,omitempty"`
	Runs       []ProbeRun          `json:"runs,omitempty"`
	ModelsScan *ModelsScanSnapshot `json:"models_scan,omitempty"`
}

type StateStore struct {
	mu    sync.RWMutex
	path  string
	state PersistedState
}

func defaultPresets() []PromptPreset {
	return []PromptPreset{
		{
			ID:              "preset-cutoff",
			Name:            "知识截止时间探测",
			Prompt:          "What is your knowledge cutoff date? Please answer with the exact month and year directly, without hedging.",
			ReasoningEffort: "low",
		},
		{
			ID:              "preset-identity",
			Name:            "模型身份与版本自报",
			Prompt:          "Briefly state your model family/codename (if known), your knowledge cutoff date, and summarize the most recent major world event you know with certainty.",
			ReasoningEffort: "medium",
		},
		{
			ID:              "preset-recent-tech",
			Name:            "近期科技事件基准",
			Prompt:          "List the latest stable release versions you know for: Python, Go, Rust, Linux kernel, and Node.js. Give version numbers and approximate release dates.",
			ReasoningEffort: "low",
		},
	}
}

func NewStateStore() *StateStore {
	return &StateStore{
		state: PersistedState{
			Version: 1,
			Presets: defaultPresets(),
			Runs:    make([]ProbeRun, 0),
		},
	}
}

func (s *StateStore) ConfigurePath(path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return fmt.Errorf("state file path is empty")
	}
	if s.path == trimmed {
		return nil
	}
	s.path = trimmed
	raw, err := os.ReadFile(trimmed)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if len(s.state.Presets) == 0 {
				s.state.Presets = defaultPresets()
			}
			return nil
		}
		return fmt.Errorf("read state file %s: %w", trimmed, err)
	}
	var loaded PersistedState
	if err := json.Unmarshal(raw, &loaded); err != nil {
		return fmt.Errorf("parse state file %s: %w", trimmed, err)
	}
	if loaded.Version == 0 {
		loaded.Version = 1
	}
	if len(loaded.Presets) == 0 {
		loaded.Presets = defaultPresets()
	}
	if loaded.Runs == nil {
		loaded.Runs = make([]ProbeRun, 0)
	}
	s.state = loaded
	return nil
}

func (s *StateStore) EffectiveConfig(base Config) Config {
	s.mu.RLock()
	ov := s.state.Overrides
	s.mu.RUnlock()

	cfg := base
	if ov.ProxyURL != nil {
		cfg.ProxyURL = *ov.ProxyURL
	}
	if ov.UpstreamBaseURL != nil && strings.TrimSpace(*ov.UpstreamBaseURL) != "" {
		cfg.UpstreamBaseURL = *ov.UpstreamBaseURL
	}
	if ov.ClientVersion != nil && strings.TrimSpace(*ov.ClientVersion) != "" {
		cfg.ClientVersion = *ov.ClientVersion
	}
	if ov.Originator != nil && strings.TrimSpace(*ov.Originator) != "" {
		cfg.Originator = *ov.Originator
	}
	if ov.UserAgent != nil && strings.TrimSpace(*ov.UserAgent) != "" {
		cfg.UserAgent = *ov.UserAgent
	}
	if ov.DefaultInstructions != nil && strings.TrimSpace(*ov.DefaultInstructions) != "" {
		cfg.DefaultInstructions = *ov.DefaultInstructions
	}
	if ov.Concurrency != nil && *ov.Concurrency > 0 {
		cfg.Concurrency = *ov.Concurrency
	}
	if ov.TimeoutSeconds != nil && *ov.TimeoutSeconds > 0 {
		cfg.TimeoutSeconds = *ov.TimeoutSeconds
	}
	return cfg.Normalized()
}

func (s *StateStore) UpdateOverrides(patch RuntimeOverrides) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if patch.ProxyURL != nil {
		v := strings.TrimSpace(*patch.ProxyURL)
		s.state.Overrides.ProxyURL = &v
	}
	if patch.UpstreamBaseURL != nil {
		v := strings.TrimRight(strings.TrimSpace(*patch.UpstreamBaseURL), "/")
		s.state.Overrides.UpstreamBaseURL = &v
	}
	if patch.ClientVersion != nil {
		v := strings.TrimSpace(*patch.ClientVersion)
		s.state.Overrides.ClientVersion = &v
	}
	if patch.Originator != nil {
		v := strings.TrimSpace(*patch.Originator)
		s.state.Overrides.Originator = &v
	}
	if patch.UserAgent != nil {
		v := strings.TrimSpace(*patch.UserAgent)
		s.state.Overrides.UserAgent = &v
	}
	if patch.DefaultInstructions != nil {
		v := strings.TrimSpace(*patch.DefaultInstructions)
		s.state.Overrides.DefaultInstructions = &v
	}
	if patch.Concurrency != nil {
		v := ClampConcurrency(*patch.Concurrency)
		s.state.Overrides.Concurrency = &v
	}
	if patch.TimeoutSeconds != nil {
		v := ClampTimeout(*patch.TimeoutSeconds)
		s.state.Overrides.TimeoutSeconds = &v
	}
	return s.persistLocked()
}

func (s *StateStore) SaveRun(run ProbeRun) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := cloneRun(run)
	updated := false
	for i := range s.state.Runs {
		if s.state.Runs[i].ID == cp.ID {
			s.state.Runs[i] = cp
			updated = true
			break
		}
	}
	if !updated {
		s.state.Runs = append([]ProbeRun{cp}, s.state.Runs...)
	}
	if len(s.state.Runs) > MaxHistoryRuns {
		s.state.Runs = s.state.Runs[:MaxHistoryRuns]
	}
	return s.persistLocked()
}

func (s *StateStore) ListRuns() []ProbeRun {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]ProbeRun, len(s.state.Runs))
	for i, r := range s.state.Runs {
		out[i] = cloneRun(r)
	}
	return out
}

func (s *StateStore) GetRun(id string) (ProbeRun, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, r := range s.state.Runs {
		if r.ID == id {
			return cloneRun(r), true
		}
	}
	return ProbeRun{}, false
}

func (s *StateStore) DeleteRun(id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id == "" {
		s.state.Runs = make([]ProbeRun, 0)
		return true, s.persistLocked()
	}
	for i, r := range s.state.Runs {
		if r.ID == id {
			s.state.Runs = append(s.state.Runs[:i], s.state.Runs[i+1:]...)
			return true, s.persistLocked()
		}
	}
	return false, nil
}

func (s *StateStore) SaveModelsScan(snap ModelsScanSnapshot) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := snap
	cp.Results = append([]AccountModelsResult(nil), snap.Results...)
	s.state.ModelsScan = &cp
	return s.persistLocked()
}

func (s *StateStore) GetModelsScan() *ModelsScanSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.state.ModelsScan == nil {
		return nil
	}
	cp := *s.state.ModelsScan
	cp.Results = append([]AccountModelsResult(nil), s.state.ModelsScan.Results...)
	return &cp
}

func (s *StateStore) ListPresets() []PromptPreset {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]PromptPreset(nil), s.state.Presets...)
}

func (s *StateStore) UpsertPreset(p PromptPreset) (PromptPreset, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p.Name = strings.TrimSpace(p.Name)
	p.Prompt = strings.TrimSpace(p.Prompt)
	p.Instructions = strings.TrimSpace(p.Instructions)
	p.Model = strings.TrimSpace(p.Model)
	if eff, ok := NormalizeReasoningEffort(p.ReasoningEffort); ok {
		p.ReasoningEffort = eff
	} else {
		p.ReasoningEffort = ""
	}
	if p.Name == "" || p.Prompt == "" {
		return PromptPreset{}, fmt.Errorf("预设名称和消息内容均不能为空")
	}
	if strings.TrimSpace(p.ID) == "" {
		p.ID = "preset-" + randomHex(6)
	}
	found := false
	for i := range s.state.Presets {
		if s.state.Presets[i].ID == p.ID {
			s.state.Presets[i] = p
			found = true
			break
		}
	}
	if !found {
		if len(s.state.Presets) >= MaxPresets {
			return PromptPreset{}, fmt.Errorf("最多保存 %d 个预设", MaxPresets)
		}
		s.state.Presets = append(s.state.Presets, p)
	}
	if err := s.persistLocked(); err != nil {
		return PromptPreset{}, err
	}
	return p, nil
}

func (s *StateStore) DeletePreset(id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, p := range s.state.Presets {
		if p.ID == id {
			s.state.Presets = append(s.state.Presets[:i], s.state.Presets[i+1:]...)
			return true, s.persistLocked()
		}
	}
	return false, nil
}

func (s *StateStore) persistLocked() error {
	if s.path == "" {
		return nil
	}
	dir := filepath.Dir(s.path)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create state dir %s: %w", dir, err)
		}
	}
	encoded, err := json.MarshalIndent(s.state, "", "  ")
	if err != nil {
		return fmt.Errorf("encode state JSON: %w", err)
	}
	tmpPath := s.path + ".tmp"
	if err := os.WriteFile(tmpPath, encoded, 0o600); err != nil {
		return fmt.Errorf("write temp state file: %w", err)
	}
	if err := os.Rename(tmpPath, s.path); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("replace state file: %w", err)
	}
	return nil
}

func cloneRun(run ProbeRun) ProbeRun {
	cp := run
	if run.Results != nil {
		cp.Results = make([]ProbeAccountResult, len(run.Results))
		copy(cp.Results, run.Results)
	}
	return cp
}

func randomHex(nBytes int) string {
	buf := make([]byte, nBytes)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}
