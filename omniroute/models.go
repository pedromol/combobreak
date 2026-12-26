package omniroute

import (
	"encoding/json"
	"fmt"
	"strconv"
)

// ModelListResponse represents the response from GET /v1/models
type ModelListResponse struct {
	Object string       `json:"object,omitempty"`
	Data   []ModelEntry `json:"data"`
}

// ModelEntry represents a single model in /v1/models
type ModelEntry struct {
	ID              string             `json:"id"`
	Object          string             `json:"object,omitempty"`
	Created         int64              `json:"created,omitempty"`
	OwnedBy         string             `json:"owned_by,omitempty"`
	Root            string             `json:"root,omitempty"`
	Name            string             `json:"name,omitempty"`
	Description     string             `json:"description,omitempty"`
	ContextLength   int64              `json:"context_length,omitempty"`
	MaxOutputTokens int64              `json:"max_output_tokens,omitempty"`
	Capabilities    *ModelCapabilities `json:"capabilities,omitempty"`
	Pricing         *ModelPricing      `json:"pricing,omitempty"`
}

// UnmarshalJSON parses ModelEntry and resolves alternative context window field names
func (m *ModelEntry) UnmarshalJSON(data []byte) error {
	type modelEntryAlias ModelEntry
	var alias modelEntryAlias
	if err := json.Unmarshal(data, &alias); err != nil {
		return err
	}
	*m = ModelEntry(alias)

	if m.ContextLength <= 0 {
		var extra struct {
			ContextLengthCamel  any `json:"contextLength,omitempty"`
			ContextWindow       any `json:"context_window,omitempty"`
			ContextWindowCamel  any `json:"contextWindow,omitempty"`
			MaxContextTokens    any `json:"max_context_tokens,omitempty"`
			MaxInputTokens      any `json:"max_input_tokens,omitempty"`
			MaxInputTokensCamel any `json:"maxInputTokens,omitempty"`
			InputTokenLimit     any `json:"inputTokenLimit,omitempty"`
		}
		if err := json.Unmarshal(data, &extra); err == nil {
			for _, candidate := range []any{
				extra.ContextLengthCamel,
				extra.ContextWindow,
				extra.ContextWindowCamel,
				extra.MaxContextTokens,
				extra.MaxInputTokens,
				extra.MaxInputTokensCamel,
				extra.InputTokenLimit,
			} {
				if v, ok := toInt64(candidate); ok && v > 0 {
					m.ContextLength = v
					break
				}
			}
		}
	}

	if m.MaxOutputTokens <= 0 {
		var extraOut struct {
			MaxOutputTokensCamel     any `json:"maxOutputTokens,omitempty"`
			MaxCompletionTokens      any `json:"max_completion_tokens,omitempty"`
			MaxCompletionTokensCamel any `json:"maxCompletionTokens,omitempty"`
			OutputTokenLimit         any `json:"output_token_limit,omitempty"`
			OutputTokenLimitCamel    any `json:"outputTokenLimit,omitempty"`
		}
		if err := json.Unmarshal(data, &extraOut); err == nil {
			for _, candidate := range []any{
				extraOut.MaxOutputTokensCamel,
				extraOut.MaxCompletionTokens,
				extraOut.MaxCompletionTokensCamel,
				extraOut.OutputTokenLimit,
				extraOut.OutputTokenLimitCamel,
			} {
				if v, ok := toInt64(candidate); ok && v > 0 {
					m.MaxOutputTokens = v
					break
				}
			}
		}
	}

	return nil
}

func toInt64(val any) (int64, bool) {
	if val == nil {
		return 0, false
	}
	switch v := val.(type) {
	case float64:
		return int64(v), true
	case int64:
		return v, true
	case int:
		return int64(v), true
	case string:
		if i, err := strconv.ParseInt(v, 10, 64); err == nil {
			return i, true
		}
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return int64(f), true
		}
	}
	return 0, false
}

// ModelCapabilities captures model features
type ModelCapabilities struct {
	ToolCalling      *bool `json:"tool_calling,omitempty"`
	Tools            *bool `json:"tools,omitempty"`
	FunctionCalling  *bool `json:"function_calling,omitempty"`
	Reasoning        *bool `json:"reasoning,omitempty"`
	Thinking         *bool `json:"thinking,omitempty"`
	SupportsThinking *bool `json:"supportsThinking,omitempty"`
	Vision           *bool `json:"vision,omitempty"`
	// EffortTiers can be an array of string tiers or a boolean
	EffortTiers any `json:"effort_tiers,omitempty"`
}

// ModelPricing represents pricing information
type ModelPricing struct {
	Input     *float64 `json:"input,omitempty"`
	Output    *float64 `json:"output,omitempty"`
	Cached    *float64 `json:"cached,omitempty"`
	Reasoning *float64 `json:"reasoning,omitempty"`
	IsFree    *bool    `json:"is_free,omitempty"`
}

// UnmarshalJSON custom unmarshaler for ModelPricing to handle numeric strings or numbers
func (p *ModelPricing) UnmarshalJSON(data []byte) error {
	type rawPricing struct {
		Input     any   `json:"input,omitempty"`
		Output    any   `json:"output,omitempty"`
		Cached    any   `json:"cached,omitempty"`
		Reasoning any   `json:"reasoning,omitempty"`
		IsFree    *bool `json:"is_free,omitempty"`
	}

	var raw rawPricing
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}

	p.IsFree = raw.IsFree
	if v, ok := toFloat64(raw.Input); ok {
		p.Input = &v
	}
	if v, ok := toFloat64(raw.Output); ok {
		p.Output = &v
	}
	if v, ok := toFloat64(raw.Cached); ok {
		p.Cached = &v
	}
	if v, ok := toFloat64(raw.Reasoning); ok {
		p.Reasoning = &v
	}

	return nil
}

func toFloat64(val any) (float64, bool) {
	if val == nil {
		return 0, false
	}
	switch v := val.(type) {
	case float64:
		return v, true
	case float32:
		return float64(v), true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case string:
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f, true
		}
	}
	return 0, false
}

// ComboStep represents an item in the combo models array
type ComboStep struct {
	Kind                          string   `json:"kind,omitempty"`
	Model                         string   `json:"model"`
	ProviderID                    string   `json:"providerId,omitempty"`
	ConnectionID                  string   `json:"connectionId,omitempty"`
	Weight                        *float64 `json:"weight,omitempty"`
	FallbackOnlyOnQuotaExhaustion *bool    `json:"fallbackOnlyOnQuotaExhaustion,omitempty"`
}

// Combo represents a combo entity in /api/combos
type Combo struct {
	ID          string      `json:"id,omitempty"`
	Name        string      `json:"name"`
	Strategy    string      `json:"strategy"`
	Description string      `json:"description,omitempty"`
	Models      []ComboStep `json:"models"`
	Config      any         `json:"config,omitempty"`
}

// CombosListResponse wraps the response when /api/combos returns an object with list of combos
type CombosListResponse struct {
	Combos []Combo `json:"combos,omitempty"`
	Data   []Combo `json:"data,omitempty"`
}

// UnmarshalCombos parses either a JSON array of Combo or an object with combos/data field
func UnmarshalCombos(data []byte) ([]Combo, error) {
	// Try parsing as array first
	var list []Combo
	if err := json.Unmarshal(data, &list); err == nil {
		return list, nil
	}

	// Try parsing as object with combos or data field
	var resp CombosListResponse
	if err := json.Unmarshal(data, &resp); err == nil {
		if resp.Combos != nil {
			return resp.Combos, nil
		}
		if resp.Data != nil {
			return resp.Data, nil
		}
	}

	return nil, fmt.Errorf("unable to parse combos response: %s", string(data))
}

// UnmarshalModelEntries parses either a JSON object with data field or a raw array of ModelEntry
func UnmarshalModelEntries(data []byte) ([]ModelEntry, error) {
	var resp ModelListResponse
	if err := json.Unmarshal(data, &resp); err == nil && resp.Data != nil {
		return resp.Data, nil
	}

	var list []ModelEntry
	if err := json.Unmarshal(data, &list); err == nil {
		return list, nil
	}

	return nil, fmt.Errorf("unable to parse model entries response: %s", string(data))
}

// ProviderTestBatchRequest payload for POST /api/providers/test-batch
type ProviderTestBatchRequest struct {
	Mode       string  `json:"mode"`
	ProviderID *string `json:"providerId"`
}

// ProviderTestDiagnosis carries diagnostic info for provider test
type ProviderTestDiagnosis struct {
	Type    string  `json:"type,omitempty"`
	Source  string  `json:"source,omitempty"`
	Message *string `json:"message,omitempty"`
	Code    *string `json:"code,omitempty"`
}

// ProviderTestResult represents a single provider's test result
type ProviderTestResult struct {
	Provider       string                 `json:"provider"`
	ConnectionID   string                 `json:"connectionId,omitempty"`
	ConnectionName string                 `json:"connectionName,omitempty"`
	AuthType       string                 `json:"authType,omitempty"`
	Valid          bool                   `json:"valid"`
	LatencyMs      int64                  `json:"latencyMs,omitempty"`
	Error          *string                `json:"error,omitempty"`
	Diagnosis      *ProviderTestDiagnosis `json:"diagnosis,omitempty"`
	StatusCode     *int                   `json:"statusCode,omitempty"`
	TestedAt       string                 `json:"testedAt,omitempty"`
}

// ProviderTestBatchSummary aggregates batch test stats
type ProviderTestBatchSummary struct {
	Total  int `json:"total"`
	Passed int `json:"passed"`
	Failed int `json:"failed"`
}

// ProviderTestBatchResponse represents response from POST /api/providers/test-batch
type ProviderTestBatchResponse struct {
	Mode       string                    `json:"mode,omitempty"`
	ProviderID *string                   `json:"providerId,omitempty"`
	Results    []ProviderTestResult      `json:"results"`
	TestedAt   string                    `json:"testedAt,omitempty"`
	Summary    *ProviderTestBatchSummary `json:"summary,omitempty"`
}

// ModelCompatOverride represents an override item in provider-models response
type ModelCompatOverride struct {
	ID               string          `json:"id"`
	IsHidden         *bool           `json:"isHidden,omitempty"`
	HiddenModalities map[string]bool `json:"hiddenModalities,omitempty"`
}

// SyncedAvailableModelsResponse represents response from GET /api/synced-available-models
type SyncedAvailableModelsResponse struct {
	Authoritative bool         `json:"authoritative,omitempty"`
	Models        []ModelEntry `json:"models,omitempty"`
}

// ProviderSyncModelsResponse represents response from POST /api/providers/{id}/sync-models?mode=import
type ProviderSyncModelsResponse struct {
	OK                   bool         `json:"ok,omitempty"`
	Provider             string       `json:"provider,omitempty"`
	Mode                 string       `json:"mode,omitempty"`
	SyncedModels         int          `json:"syncedModels,omitempty"`
	AvailableModelsCount int          `json:"availableModelsCount,omitempty"`
	ImportedCount        int          `json:"importedCount,omitempty"`
	UpdatedCount         int          `json:"updatedCount,omitempty"`
	AddedModelIDs        []string     `json:"addedModelIds,omitempty"`
	RemovedModelIDs      []string     `json:"removedModelIds,omitempty"`
	Models               []ModelEntry `json:"models,omitempty"`
	ImportedModels       []ModelEntry `json:"importedModels,omitempty"`
	Warning              string       `json:"warning,omitempty"`
	Error                string       `json:"error,omitempty"`
}

// ProviderModelsResponse represents response from GET /api/provider-models
type ProviderModelsResponse struct {
	Models                 []ModelEntry          `json:"models"`
	ModelCompatOverrides   []ModelCompatOverride `json:"modelCompatOverrides,omitempty"`
	HiddenModelsByProvider map[string][]string   `json:"hiddenModelsByProvider,omitempty"`
	EndpointAdapters       map[string]string     `json:"endpointAdapters,omitempty"`
}

// PatchProviderModelsBatchRequest payload for batch PATCH /api/provider-models
type PatchProviderModelsBatchRequest struct {
	IsHidden bool     `json:"isHidden"`
	ModelIDs []string `json:"modelIds"`
	Modality string   `json:"modality,omitempty"`
}

// PatchProviderModelRequest payload for single model PATCH /api/provider-models?provider=...&modelId=...
type PatchProviderModelRequest struct {
	IsHidden bool   `json:"isHidden"`
	Modality string `json:"modality,omitempty"`
}

// ModelTestRequest payload for POST /api/models/test
type ModelTestRequest struct {
	ProviderID string `json:"providerId"`
	ModelID    string `json:"modelId"`
}

// ModelTestResponse represents response from POST /api/models/test
type ModelTestResponse struct {
	Status       string `json:"status"` // "ok" or "error"
	LatencyMs    int64  `json:"latencyMs,omitempty"`
	ResponseText string `json:"responseText,omitempty"`
	Error        string `json:"error,omitempty"`
	StatusCode   int    `json:"statusCode,omitempty"`
}

// ChatToolFunction defines the function schema of a tool in a chat completions request
type ChatToolFunction struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters,omitempty"`
}

// ChatTool defines a tool in a chat completions request
type ChatTool struct {
	Type     string           `json:"type"`
	Function ChatToolFunction `json:"function"`
}

// ChatToolCallFunction represents the invoked function name and JSON arguments
type ChatToolCallFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// ChatToolCall represents a single tool call returned by an assistant message
type ChatToolCall struct {
	ID       string               `json:"id,omitempty"`
	Type     string               `json:"type,omitempty"`
	Function ChatToolCallFunction `json:"function"`
}

// ChatMessage represents a single message in a chat completions request or response
type ChatMessage struct {
	Role             string         `json:"role"`
	Content          string         `json:"content"`
	ReasoningContent string         `json:"reasoning_content,omitempty"`
	ToolCalls        []ChatToolCall `json:"tool_calls,omitempty"`
}

// ChatCompletionRequest payload for POST /v1/chat/completions
type ChatCompletionRequest struct {
	Model       string        `json:"model"`
	Messages    []ChatMessage `json:"messages"`
	Tools       []ChatTool    `json:"tools,omitempty"`
	ToolChoice  any           `json:"tool_choice,omitempty"`
	MaxTokens   int           `json:"max_tokens,omitempty"`
	Temperature float64       `json:"temperature"`
	Stream      bool          `json:"stream"`
}

// ChatCompletionChoice represents one choice in POST /v1/chat/completions response
type ChatCompletionChoice struct {
	Index        int         `json:"index"`
	Message      ChatMessage `json:"message"`
	FinishReason string      `json:"finish_reason,omitempty"`
}

// ChatCompletionError represents an API error body returned by /v1/chat/completions
type ChatCompletionError struct {
	Message string `json:"message,omitempty"`
	Type    string `json:"type,omitempty"`
	Code    any    `json:"code,omitempty"`
}

// ChatCompletionResponse represents response from POST /v1/chat/completions
type ChatCompletionResponse struct {
	ID      string                 `json:"id,omitempty"`
	Model   string                 `json:"model,omitempty"`
	Choices []ChatCompletionChoice `json:"choices,omitempty"`
	Error   *ChatCompletionError   `json:"error,omitempty"`
}
