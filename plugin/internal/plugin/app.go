package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
)

type App struct {
	hostCaller HostCaller
	store      *StateStore
	client     *CodexClient

	cfgMu   sync.RWMutex
	baseCfg Config

	runMu        sync.Mutex
	activeRun    *ProbeRun
	activeCancel context.CancelFunc
	activeWG     sync.WaitGroup
}

func NewApp() *App {
	return &App{
		store:   NewStateStore(),
		client:  NewCodexClient(),
		baseCfg: DefaultConfig(),
	}
}

func (a *App) SetHostCaller(caller HostCaller) {
	a.hostCaller = caller
}

func (a *App) effectiveConfig() Config {
	a.cfgMu.RLock()
	base := a.baseCfg
	a.cfgMu.RUnlock()
	return a.store.EffectiveConfig(base)
}

func (a *App) HandleMethod(method string, request []byte) ([]byte, error) {
	switch method {
	case MethodPluginRegister, MethodPluginReconfigure:
		if err := a.configure(request); err != nil {
			return nil, err
		}
		return OKEnvelope(a.registration())
	case MethodManagementRegister:
		return OKEnvelope(managementRegistration())
	case MethodManagementHandle:
		return a.handleManagement(request)
	default:
		return ErrorEnvelope("unknown_method", "unsupported plugin method: "+method, http.StatusNotFound), nil
	}
}

func (a *App) Shutdown() {
	a.CancelActiveRun()
	a.activeWG.Wait()
}

func (a *App) configure(raw []byte) error {
	var req LifecycleRequest
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			return fmt.Errorf("parse lifecycle request: %w", err)
		}
	}
	cfg, err := DecodeConfig(req.ConfigYAML)
	if err != nil {
		return err
	}
	if err := a.store.ConfigurePath(cfg.StateFile); err != nil {
		return err
	}
	a.cfgMu.Lock()
	a.baseCfg = cfg
	a.cfgMu.Unlock()
	return nil
}

func (a *App) registration() Registration {
	defaults := DefaultConfig()
	return Registration{
		SchemaVersion: SchemaVersion,
		Metadata: Metadata{
			Name:             PluginName,
			Version:          Version,
			Author:           Author,
			GitHubRepository: GitHubRepository,
			Logo:             pluginLogo,
			ConfigFields: []ConfigField{
				{
					Name:        "proxy_url",
					Type:        "string",
					Default:     defaults.ProxyURL,
					Description: "Outbound HTTP/SOCKS5 proxy URL for Codex probe requests",
				},
				{
					Name:        "upstream_base_url",
					Type:        "string",
					Default:     defaults.UpstreamBaseURL,
					Description: "Upstream ChatGPT Codex API base URL",
				},
				{
					Name:        "client_version",
					Type:        "string",
					Default:     defaults.ClientVersion,
					Description: "client_version query parameter for /models catalog scan",
				},
				{
					Name:        "originator",
					Type:        "string",
					Default:     defaults.Originator,
					Description: "Codex Originator header",
				},
				{
					Name:        "user_agent",
					Type:        "string",
					Default:     defaults.UserAgent,
					Description: "Codex User-Agent header",
				},
				{
					Name:        "default_instructions",
					Type:        "string",
					Default:     defaults.DefaultInstructions,
					Description: "Default system instructions for probe requests",
				},
				{
					Name:        "concurrency",
					Type:        "integer",
					Default:     defaults.Concurrency,
					Description: "Default concurrent probe workers (1-16)",
				},
				{
					Name:        "timeout_seconds",
					Type:        "integer",
					Default:     defaults.TimeoutSeconds,
					Description: "Per-account probe timeout in seconds",
				},
				{
					Name:        "state_file",
					Type:        "string",
					Default:     defaults.StateFile,
					Description: "Path to persistent run history, presets, and overrides JSON file",
				},
			},
		},
		Capabilities: Capabilities{
			UsagePlugin:   false,
			ManagementAPI: true,
		},
	}
}
