package omniroute

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestClient_GetModels(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-api-key" {
			t.Errorf("missing or invalid Authorization header: %s", r.Header.Get("Authorization"))
		}

		resp := ModelListResponse{
			Object: "list",
			Data: []ModelEntry{
				{
					ID: "openrouter/model-a:free",
					Capabilities: &ModelCapabilities{
						ToolCalling: boolPtr(true),
						Reasoning:   boolPtr(true),
					},
				},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer ts.Close()

	client := NewClient(ts.URL, "test-api-key", ts.Client())
	models, err := client.GetModels(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(models) != 1 || models[0].ID != "openrouter/model-a:free" {
		t.Errorf("unexpected models received: %+v", models)
	}
}

func TestClient_UpsertCombo_CreateNew(t *testing.T) {
	var createdCombo *Combo

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/combos":
			// Return empty list of combos
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]Combo{})
		case r.Method == http.MethodPost && r.URL.Path == "/api/combos":
			var c Combo
			if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
				t.Fatalf("failed to decode post body: %v", err)
			}
			createdCombo = &c
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true})
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	client := NewClient(ts.URL, "test-key", ts.Client())
	combo := Combo{
		Name:     "combobreak",
		Strategy: "priority",
		Models: []ComboStep{
			{Model: "openrouter/model-a:free"},
		},
	}

	action, err := client.UpsertCombo(context.Background(), combo)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if action != "created" {
		t.Errorf("expected action 'created', got %s", action)
	}
	if createdCombo == nil || createdCombo.Name != "combobreak" {
		t.Errorf("expected combo to be created with name combobreak, got %+v", createdCombo)
	}
}

func TestClient_UpsertCombo_UpdateExisting(t *testing.T) {
	var updatedCombo *Combo

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/combos":
			// Return list containing combobreak
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]Combo{
				{
					ID:       "combo-existing-id",
					Name:     "combobreak",
					Strategy: "priority",
				},
			})
		case r.Method == http.MethodPut && r.URL.Path == "/api/combos/combo-existing-id":
			var c Combo
			if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
				t.Fatalf("failed to decode put body: %v", err)
			}
			updatedCombo = &c
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true})
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	client := NewClient(ts.URL, "test-key", ts.Client())
	combo := Combo{
		Name:     "combobreak",
		Strategy: "priority",
		Models: []ComboStep{
			{Model: "openrouter/model-a:free"},
			{Model: "openrouter/model-b:free"},
		},
	}

	action, err := client.UpsertCombo(context.Background(), combo)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if action != "updated" {
		t.Errorf("expected action 'updated', got %s", action)
	}
	if updatedCombo == nil || len(updatedCombo.Models) != 2 {
		t.Errorf("expected combo with 2 models updated, got %+v", updatedCombo)
	}
}

func TestClient_TestBatchProviders(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/providers/test-batch" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}

		var req ProviderTestBatchRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("failed to decode req body: %v", err)
		}
		if req.Mode != "all" {
			t.Errorf("expected mode 'all', got %s", req.Mode)
		}

		resp := ProviderTestBatchResponse{
			Results: []ProviderTestResult{
				{Provider: "github", Valid: true},
				{Provider: "ollama-cloud", Valid: true},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer ts.Close()

	client := NewClient(ts.URL, "key", ts.Client())
	results, err := client.TestBatchProviders(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 2 || results[0].Provider != "github" {
		t.Errorf("unexpected results: %+v", results)
	}
}

func TestClient_SyncAvailableModels(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/synced-available-models" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.URL.Query().Get("provider") != "ollama-cloud" {
			t.Errorf("expected provider 'ollama-cloud', got %s", r.URL.Query().Get("provider"))
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"authoritative": true, "models": [{"id": "auto", "inputTokenLimit": 1000000}]}`))
	}))
	defer ts.Close()

	client := NewClient(ts.URL, "key", ts.Client())
	models, err := client.SyncAvailableModels(context.Background(), "ollama-cloud")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(models) != 1 || models[0].ID != "auto" || models[0].ContextLength != 1000000 {
		t.Fatalf("unexpected synced models: %+v", models)
	}
}

func TestClient_GetProviderModels(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/provider-models" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.URL.Query().Get("provider") != "ollama-cloud" {
			t.Errorf("expected provider 'ollama-cloud', got %s", r.URL.Query().Get("provider"))
		}

		resp := ProviderModelsResponse{
			ModelCompatOverrides: []ModelCompatOverride{
				{ID: "deepseek-v4.1-flash:1017"},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer ts.Close()

	client := NewClient(ts.URL, "key", ts.Client())
	resp, err := client.GetProviderModels(context.Background(), "ollama-cloud")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resp.ModelCompatOverrides) != 1 || resp.ModelCompatOverrides[0].ID != "deepseek-v4.1-flash:1017" {
		t.Errorf("unexpected response: %+v", resp)
	}
}

func TestClient_UnhideProviderModels(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPatch || r.URL.Path != "/api/provider-models" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.URL.Query().Get("provider") != "ollama-cloud" {
			t.Errorf("expected provider 'ollama-cloud', got %s", r.URL.Query().Get("provider"))
		}

		var req PatchProviderModelsBatchRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("failed to decode req body: %v", err)
		}
		if req.IsHidden || req.Modality != "chat" || len(req.ModelIDs) != 1 || req.ModelIDs[0] != "gemma4:31b" {
			t.Errorf("unexpected req body: %+v", req)
		}

		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok": true}`))
	}))
	defer ts.Close()

	client := NewClient(ts.URL, "key", ts.Client())
	if err := client.UnhideProviderModels(context.Background(), "ollama-cloud", []string{"gemma4:31b"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestClient_TestModel_SuccessAndFunctionalError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/models/test" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}

		var req ModelTestRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("failed to decode req body: %v", err)
		}

		w.Header().Set("Content-Type", "application/json")
		if req.ModelID == "ok-model" {
			_ = json.NewEncoder(w).Encode(ModelTestResponse{
				Status:       "ok",
				LatencyMs:    123,
				ResponseText: "pong",
			})
		} else if req.ModelID == "timeout-model" {
			w.WriteHeader(http.StatusGatewayTimeout) // 504
			_ = json.NewEncoder(w).Encode(ModelTestResponse{
				Status:    "error",
				LatencyMs: 30000,
				Error:     "No model output within 30s",
			})
		} else {
			w.WriteHeader(http.StatusPaymentRequired) // 402
			_ = json.NewEncoder(w).Encode(ModelTestResponse{
				Status:     "error",
				LatencyMs:  456,
				Error:      "quota exhausted",
				StatusCode: 402,
			})
		}
	}))
	defer ts.Close()

	client := NewClient(ts.URL, "key", ts.Client())

	// Test success
	okResp, err := client.TestModel(context.Background(), "github", "ok-model")
	if err != nil {
		t.Fatalf("unexpected error for ok-model: %v", err)
	}
	if okResp.Status != "ok" || okResp.ResponseText != "pong" {
		t.Errorf("unexpected okResp: %+v", okResp)
	}

	// Test functional error (402 quota error)
	errResp, err := client.TestModel(context.Background(), "github", "exhausted-model")
	if err != nil {
		t.Fatalf("unexpected transport error for exhausted-model: %v", err)
	}
	if errResp.Status != "error" || errResp.StatusCode != 402 {
		t.Errorf("unexpected errResp: %+v", errResp)
	}

	// Test functional error (504 timeout error without retrying)
	timeoutResp, err := client.TestModel(context.Background(), "github", "timeout-model")
	if err != nil {
		t.Fatalf("unexpected transport error for timeout-model: %v", err)
	}
	if timeoutResp.Status != "error" || timeoutResp.StatusCode != 504 {
		t.Errorf("unexpected timeoutResp: %+v", timeoutResp)
	}
}

func TestClient_HideProviderModel(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPatch || r.URL.Path != "/api/provider-models" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.URL.Query().Get("provider") != "ollama-cloud" {
			t.Errorf("expected provider 'ollama-cloud', got %s", r.URL.Query().Get("provider"))
		}
		if r.URL.Query().Get("modelId") != "mistral-large-3:675b" {
			t.Errorf("expected modelId 'mistral-large-3:675b', got %s", r.URL.Query().Get("modelId"))
		}

		var req PatchProviderModelRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("failed to decode req body: %v", err)
		}
		if !req.IsHidden || req.Modality != "chat" {
			t.Errorf("unexpected patch body: %+v", req)
		}

		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok": true}`))
	}))
	defer ts.Close()

	client := NewClient(ts.URL, "key", ts.Client())
	if err := client.HideProviderModel(context.Background(), "ollama-cloud", "mistral-large-3:675b"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestClient_RetryWithBackoff_Transient500(t *testing.T) {
	attempts := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		if attempts < 3 {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("internal error"))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok": true}`))
	}))
	defer ts.Close()

	client := NewClient(ts.URL, "key", ts.Client())
	client.RetryBaseDelay = 5 * time.Millisecond // fast backoff in test

	respBody, status, err := client.doRequestWithRetry(context.Background(), http.MethodGet, "/test", nil, 3)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if status != http.StatusOK || string(respBody) != `{"ok": true}` {
		t.Errorf("unexpected response: status=%d, body=%s", status, string(respBody))
	}
	if attempts != 3 {
		t.Errorf("expected 3 attempts, got %d", attempts)
	}
}

func TestNewClient_DefaultHTTPClient(t *testing.T) {
	client := NewClient("http://localhost:20128", "test-key", nil)
	if client.HTTPClient == nil {
		t.Fatal("expected non-nil HTTPClient")
	}
	if client.HTTPClient.Timeout != 60*time.Second {
		t.Errorf("expected default timeout 60s, got %v", client.HTTPClient.Timeout)
	}
}

func TestClient_ProbeModelChat_RequiresToolCall(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req ChatCompletionRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("failed to decode request: %v", err)
		}
		if len(req.Messages) != 1 || req.Messages[0].Role != "user" {
			t.Fatalf("expected single user message without system prompt, got %+v", req.Messages)
		}
		if len(req.Tools) != 1 || req.Tools[0].Function.Name != probeToolName {
			t.Fatalf("expected %s tool definition in request, got %+v", probeToolName, req.Tools)
		}
		if req.ToolChoice != "auto" {
			t.Fatalf("expected tool_choice=auto, got %v", req.ToolChoice)
		}
		w.Header().Set("Content-Type", "application/json")
		switch req.Model {
		case "prov/valid-tool-call":
			_ = json.NewEncoder(w).Encode(ChatCompletionResponse{
				Choices: []ChatCompletionChoice{{
					Message: ChatMessage{
						Role: "assistant",
						ToolCalls: []ChatToolCall{{
							ID:   "call_1",
							Type: "function",
							Function: ChatToolCallFunction{
								Name:      probeToolName,
								Arguments: `{"status":"pong"}`,
							},
						}},
					},
				}},
			})
		case "prov/plain-text-pong":
			_ = json.NewEncoder(w).Encode(ChatCompletionResponse{
				Choices: []ChatCompletionChoice{{
					Message: ChatMessage{Role: "assistant", Content: "Pong."},
				}},
			})
		case "prov/no-credits-http200":
			_ = json.NewEncoder(w).Encode(ChatCompletionResponse{
				Choices: []ChatCompletionChoice{{
					Message: ChatMessage{Role: "assistant", Content: "Your account has no credits left. Please top up."},
				}},
			})
		case "prov/reasoning-only-no-content":
			_ = json.NewEncoder(w).Encode(ChatCompletionResponse{
				Choices: []ChatCompletionChoice{{
					Message: ChatMessage{Role: "assistant", Content: "", ReasoningContent: "I should call probe_ack with pong"},
				}},
			})
		case "prov/wrong-tool-name":
			_ = json.NewEncoder(w).Encode(ChatCompletionResponse{
				Choices: []ChatCompletionChoice{{
					Message: ChatMessage{
						Role: "assistant",
						ToolCalls: []ChatToolCall{{
							ID:   "call_2",
							Type: "function",
							Function: ChatToolCallFunction{
								Name:      "other_tool",
								Arguments: `{"status":"pong"}`,
							},
						}},
					},
				}},
			})
		case "prov/invalid-tool-json":
			_ = json.NewEncoder(w).Encode(ChatCompletionResponse{
				Choices: []ChatCompletionChoice{{
					Message: ChatMessage{
						Role: "assistant",
						ToolCalls: []ChatToolCall{{
							ID:   "call_3",
							Type: "function",
							Function: ChatToolCallFunction{
								Name:      probeToolName,
								Arguments: `{not-json`,
							},
						}},
					},
				}},
			})
		case "prov/wrong-tool-arg":
			_ = json.NewEncoder(w).Encode(ChatCompletionResponse{
				Choices: []ChatCompletionChoice{{
					Message: ChatMessage{
						Role: "assistant",
						ToolCalls: []ChatToolCall{{
							ID:   "call_4",
							Type: "function",
							Function: ChatToolCallFunction{
								Name:      probeToolName,
								Arguments: `{"status":"ok"}`,
							},
						}},
					},
				}},
			})
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer ts.Close()

	client := NewClient(ts.URL, "key", ts.Client())

	okResp, err := client.ProbeModelChat(context.Background(), "prov", "valid-tool-call", 64)
	if err != nil {
		t.Fatalf("unexpected error for valid-tool-call: %v", err)
	}
	if okResp.Status != "ok" {
		t.Errorf("expected ok for valid-tool-call, got %+v", okResp)
	}

	plainTextResp, err := client.ProbeModelChat(context.Background(), "prov", "plain-text-pong", 64)
	if err != nil {
		t.Fatalf("unexpected error for plain-text-pong: %v", err)
	}
	if plainTextResp.Status != "error" || !strings.Contains(plainTextResp.Error, "did not return a tool call") {
		t.Errorf("expected error mentioning missing tool call for plain-text-pong, got %+v", plainTextResp)
	}

	noCreditsResp, err := client.ProbeModelChat(context.Background(), "prov", "no-credits-http200", 64)
	if err != nil {
		t.Fatalf("unexpected error for no-credits-http200: %v", err)
	}
	if noCreditsResp.Status != "error" || !strings.Contains(noCreditsResp.Error, "did not return a tool call") {
		t.Errorf("expected error for no-credits-http200, got %+v", noCreditsResp)
	}

	reasoningOnlyResp, err := client.ProbeModelChat(context.Background(), "prov", "reasoning-only-no-content", 64)
	if err != nil {
		t.Fatalf("unexpected error for reasoning-only-no-content: %v", err)
	}
	if reasoningOnlyResp.Status != "error" || !strings.Contains(reasoningOnlyResp.Error, "did not return a tool call") {
		t.Errorf("expected error mentioning missing tool call for reasoning-only-no-content, got %+v", reasoningOnlyResp)
	}

	wrongNameResp, err := client.ProbeModelChat(context.Background(), "prov", "wrong-tool-name", 64)
	if err != nil {
		t.Fatalf("unexpected error for wrong-tool-name: %v", err)
	}
	if wrongNameResp.Status != "error" || !strings.Contains(wrongNameResp.Error, "unexpected tool call") {
		t.Errorf("expected unexpected tool call error, got %+v", wrongNameResp)
	}

	invalidJSONResp, err := client.ProbeModelChat(context.Background(), "prov", "invalid-tool-json", 64)
	if err != nil {
		t.Fatalf("unexpected error for invalid-tool-json: %v", err)
	}
	if invalidJSONResp.Status != "error" || !strings.Contains(invalidJSONResp.Error, "invalid tool call arguments JSON") {
		t.Errorf("expected invalid JSON error, got %+v", invalidJSONResp)
	}

	wrongArgResp, err := client.ProbeModelChat(context.Background(), "prov", "wrong-tool-arg", 64)
	if err != nil {
		t.Fatalf("unexpected error for wrong-tool-arg: %v", err)
	}
	if wrongArgResp.Status != "error" || !strings.Contains(wrongArgResp.Error, "missing expected status 'pong'") {
		t.Errorf("expected missing expected status error, got %+v", wrongArgResp)
	}
}

func TestClient_ImportProviderModels(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}
		if r.URL.Query().Get("mode") != "import" {
			t.Errorf("expected mode=import, got %q", r.URL.Query().Get("mode"))
		}

		switch r.URL.Path {
		case "/api/providers/conn-123/sync-models":
			_ = json.NewEncoder(w).Encode(ProviderSyncModelsResponse{
				OK:                   true,
				Provider:             "openrouter",
				Mode:                 "merge",
				SyncedModels:         12,
				AvailableModelsCount: 15,
				ImportedCount:        3,
				UpdatedCount:         1,
				AddedModelIDs:        []string{"model-a", "model-b"},
			})
		case "/api/providers/conn-404/sync-models":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"Connection not found"}`))
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	client := NewClient(ts.URL, "key", ts.Client())
	client.RetryBaseDelay = 5 * time.Millisecond

	resp, err := client.ImportProviderModels(context.Background(), "conn-123")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !resp.OK || resp.SyncedModels != 12 || resp.ImportedCount != 3 || len(resp.AddedModelIDs) != 2 {
		t.Errorf("unexpected import response: %+v", resp)
	}

	if _, err := client.ImportProviderModels(context.Background(), "conn-404"); err == nil {
		t.Error("expected error for HTTP 404, got nil")
	}

	if _, err := client.ImportProviderModels(context.Background(), "   "); err == nil {
		t.Error("expected error for empty connection ID, got nil")
	}
}
