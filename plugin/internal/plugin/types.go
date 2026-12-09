package plugin

import (
	"encoding/json"
	"net/http"
	"net/url"
	"time"
)

const (
	ABIVersion    uint32 = 1
	SchemaVersion uint32 = 7
)

const (
	PluginID         = "cpa-codex-probe"
	PluginName       = "cpa-codex-probe"
	Version          = "0.1.1"
	Author           = "Glasden"
	GitHubRepository = "https://github.com/Glasden/cpa-codex-probe"
	MenuLabel        = "Codex Probe"
	MenuDescription  = "一键给 Codex 凭证群发同一消息并对比回复，支持模型与思考强度选择"
)

const (
	MethodPluginRegister     = "plugin.register"
	MethodPluginReconfigure  = "plugin.reconfigure"
	MethodManagementRegister = "management.register"
	MethodManagementHandle   = "management.handle"
)

const (
	hostAuthList   = "host.auth.list"
	hostAuthGet    = "host.auth.get"
	hostAuthModels = "host.auth.models"
	hostLog        = "host.log"
)

type HostCaller func(method string, payload any) (json.RawMessage, error)

type Envelope struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *EnvelopeError  `json:"error,omitempty"`
}

type EnvelopeError struct {
	Code       string `json:"code"`
	Message    string `json:"message"`
	HTTPStatus int    `json:"http_status,omitempty"`
}

func OKEnvelope(v any) ([]byte, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return json.Marshal(Envelope{OK: true, Result: raw})
}

func ErrorEnvelope(code, message string, httpStatus int) []byte {
	raw, _ := json.Marshal(Envelope{
		OK: false,
		Error: &EnvelopeError{
			Code:       code,
			Message:    message,
			HTTPStatus: httpStatus,
		},
	})
	return raw
}

type LifecycleRequest struct {
	ConfigYAML []byte `json:"config_yaml"`
}

type Registration struct {
	SchemaVersion uint32       `json:"schema_version"`
	Metadata      Metadata     `json:"metadata"`
	Capabilities  Capabilities `json:"capabilities"`
}

type Metadata struct {
	Name             string        `json:"Name"`
	Version          string        `json:"Version"`
	Author           string        `json:"Author"`
	GitHubRepository string        `json:"GitHubRepository"`
	Logo             string        `json:"Logo"`
	ConfigFields     []ConfigField `json:"ConfigFields"`
}

type ConfigField struct {
	Name        string `json:"Name"`
	Type        string `json:"Type"`
	Default     any    `json:"Default"`
	Description string `json:"Description"`
}

type Capabilities struct {
	UsagePlugin   bool `json:"usage_plugin"`
	ManagementAPI bool `json:"management_api"`
}

type ManagementRegistrationResponse struct {
	Routes    []ManagementRoute `json:"routes,omitempty"`
	Resources []ResourceRoute   `json:"resources,omitempty"`
}

type ManagementRoute struct {
	Method      string `json:"Method"`
	Path        string `json:"Path"`
	Description string `json:"Description,omitempty"`
}

type ResourceRoute struct {
	Path        string `json:"Path"`
	Menu        string `json:"Menu,omitempty"`
	Description string `json:"Description,omitempty"`
}

type ManagementRequest struct {
	Method         string      `json:"Method"`
	Path           string      `json:"Path"`
	Headers        http.Header `json:"Headers"`
	Query          url.Values  `json:"Query"`
	Body           []byte      `json:"Body"`
	HostCallbackID string      `json:"host_callback_id,omitempty"`
}

type ManagementResponse struct {
	StatusCode int         `json:"StatusCode,omitempty"`
	Headers    http.Header `json:"Headers,omitempty"`
	Body       []byte      `json:"Body,omitempty"`
}

type HostAuthFileEntry struct {
	ID             string    `json:"id,omitempty"`
	AuthIndex      string    `json:"auth_index,omitempty"`
	Name           string    `json:"name"`
	Type           string    `json:"type,omitempty"`
	Provider       string    `json:"provider,omitempty"`
	Label          string    `json:"label,omitempty"`
	Note           string    `json:"note,omitempty"`
	Status         string    `json:"status,omitempty"`
	StatusMessage  string    `json:"status_message,omitempty"`
	Disabled       bool      `json:"disabled,omitempty"`
	Unavailable    bool      `json:"unavailable,omitempty"`
	RuntimeOnly    bool      `json:"runtime_only,omitempty"`
	Source         string    `json:"source,omitempty"`
	Path           string    `json:"path,omitempty"`
	Email          string    `json:"email,omitempty"`
	AccountType    string    `json:"account_type,omitempty"`
	Account        string    `json:"account,omitempty"`
	Priority       int       `json:"priority,omitempty"`
	LastRefresh    time.Time `json:"last_refresh,omitempty"`
	NextRetryAfter time.Time `json:"next_retry_after,omitempty"`
	UpdatedAt      time.Time `json:"updated_at,omitempty"`
	ModTime        time.Time `json:"modtime,omitempty"`
}

type HostAuthModels struct {
	ID        string   `json:"id"`
	AuthIndex string   `json:"auth_index"`
	Provider  string   `json:"provider"`
	Models    []string `json:"models"`
}

type CodexAccountView struct {
	AuthIndex      string      `json:"auth_index"`
	ID             string      `json:"id"`
	Name           string      `json:"name"`
	Email          string      `json:"email"`
	PlanType       string      `json:"plan_type,omitempty"`
	AccountID      string      `json:"account_id,omitempty"`
	CPAStatus      string      `json:"cpa_status,omitempty"`
	StatusMessage  string      `json:"status_message,omitempty"`
	Disabled       bool        `json:"disabled"`
	Unavailable    bool        `json:"unavailable"`
	Health         HealthState `json:"health"`
	HealthReason   string      `json:"health_reason,omitempty"`
	HasToken       bool        `json:"has_token"`
	TokenExpired   bool        `json:"token_expired"`
	TokenExpiresAt string      `json:"token_expires_at,omitempty"`
	LastRefresh    time.Time   `json:"last_refresh,omitempty"`
	NextRetryAfter time.Time   `json:"next_retry_after,omitempty"`
	Models         []string    `json:"models,omitempty"`
}

type CodexCredential struct {
	AuthIndex      string
	ID             string
	Name           string
	Email          string
	PlanType       string
	AccountID      string
	Health         HealthState
	AccessToken    string
	TokenExpired   bool
	TokenExpiresAt string
}

type ProbeRequest struct {
	Model           string   `json:"model"`
	ReasoningEffort string   `json:"reasoning_effort"`
	Prompt          string   `json:"prompt"`
	Instructions    string   `json:"instructions"`
	ServiceTier     string   `json:"service_tier,omitempty"`
	AuthIndexes     []string `json:"auth_indexes,omitempty"`
	IncludeCooling  bool     `json:"include_cooling,omitempty"`
	IncludeDisabled bool     `json:"include_disabled,omitempty"`
	Concurrency     int      `json:"concurrency,omitempty"`
	TimeoutSeconds  int      `json:"timeout_seconds,omitempty"`
	ProxyURL        string   `json:"proxy_url,omitempty"`
}

type ProbeAccountResult struct {
	AuthIndex            string    `json:"auth_index"`
	ID                   string    `json:"id,omitempty"`
	Name                 string    `json:"name"`
	Email                string    `json:"email"`
	PlanType             string    `json:"plan_type,omitempty"`
	AccountID            string    `json:"account_id,omitempty"`
	Health               string    `json:"health,omitempty"`
	Status               string    `json:"status"` // queued, running, thinking, streaming, succeeded, failed, cancelled
	StartedAt            time.Time `json:"started_at,omitempty"`
	FinishedAt           time.Time `json:"finished_at,omitempty"`
	TTFTMs               int64     `json:"ttft_ms,omitempty"`
	DurationMs           int64     `json:"duration_ms,omitempty"`
	HTTPStatus           int       `json:"http_status,omitempty"`
	Error                string    `json:"error,omitempty"`
	ActualModel          string    `json:"actual_model,omitempty"`
	ActualEffort         string    `json:"actual_effort,omitempty"`
	ResponseID           string    `json:"response_id,omitempty"`
	RequestID            string    `json:"request_id,omitempty"`
	ModelsETag           string    `json:"models_etag,omitempty"`
	UpstreamPlanType     string    `json:"upstream_plan_type,omitempty"`
	ActiveLimit          string    `json:"active_limit,omitempty"`
	PrimaryUsedPercent   string    `json:"primary_used_percent,omitempty"`
	SecondaryUsedPercent string    `json:"secondary_used_percent,omitempty"`
	Reply                string    `json:"reply,omitempty"`
	ReasoningSummary     string    `json:"reasoning_summary,omitempty"`
	InputTokens          int       `json:"input_tokens,omitempty"`
	OutputTokens         int       `json:"output_tokens,omitempty"`
	ReasoningTokens      int       `json:"reasoning_tokens,omitempty"`
	TotalTokens          int       `json:"total_tokens,omitempty"`
}

type ProbeRun struct {
	ID              string               `json:"id"`
	Status          string               `json:"status"` // running, completed, cancelled
	CreatedAt       time.Time            `json:"created_at"`
	FinishedAt      time.Time            `json:"finished_at,omitempty"`
	Model           string               `json:"model"`
	ReasoningEffort string               `json:"reasoning_effort"`
	Prompt          string               `json:"prompt"`
	Instructions    string               `json:"instructions,omitempty"`
	ServiceTier     string               `json:"service_tier,omitempty"`
	Concurrency     int                  `json:"concurrency"`
	TimeoutSeconds  int                  `json:"timeout_seconds"`
	ProxyURL        string               `json:"proxy_url,omitempty"`
	Total           int                  `json:"total"`
	Completed       int                  `json:"completed"`
	Succeeded       int                  `json:"succeeded"`
	Failed          int                  `json:"failed"`
	Cancelled       int                  `json:"cancelled"`
	Results         []ProbeAccountResult `json:"results"`
}

type UpstreamModelInfo struct {
	Slug          string   `json:"slug"`
	DisplayName   string   `json:"display_name,omitempty"`
	DefaultEffort string   `json:"default_effort,omitempty"`
	Efforts       []string `json:"efforts,omitempty"`
}

type AccountModelsResult struct {
	AuthIndex  string              `json:"auth_index"`
	Name       string              `json:"name"`
	Email      string              `json:"email"`
	PlanType   string              `json:"plan_type,omitempty"`
	Status     string              `json:"status"` // succeeded, failed
	HTTPStatus int                 `json:"http_status,omitempty"`
	Error      string              `json:"error,omitempty"`
	DurationMs int64               `json:"duration_ms,omitempty"`
	ModelsETag string              `json:"models_etag,omitempty"`
	Models     []UpstreamModelInfo `json:"models,omitempty"`
}

type ModelsScanSnapshot struct {
	FetchedAt time.Time             `json:"fetched_at"`
	Total     int                   `json:"total"`
	Succeeded int                   `json:"succeeded"`
	Failed    int                   `json:"failed"`
	Results   []AccountModelsResult `json:"results"`
}

type PromptPreset struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Prompt          string `json:"prompt"`
	Instructions    string `json:"instructions,omitempty"`
	Model           string `json:"model,omitempty"`
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
}
