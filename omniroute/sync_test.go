package omniroute

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSyncCoordinator_HappyPath(t *testing.T) {
	var (
		batchCalled     int32
		syncedCalled    int32
		provModelsCalls int32
		unhideCalls     int32
		modelTests      int32
		hideCalls       int32
		comboPosts      int32
	)

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			resp := ModelListResponse{
				Data: []ModelEntry{
					{
						ID: "good-model",
						Capabilities: &ModelCapabilities{
							ToolCalling: boolPtr(true),
							Reasoning:   boolPtr(true),
						},
					},
					{
						ID: "bad-model",
						Capabilities: &ModelCapabilities{
							ToolCalling: boolPtr(true),
							Reasoning:   boolPtr(true),
						},
					},
					{
						ID: "no-tools-model",
						Capabilities: &ModelCapabilities{
							ToolCalling: boolPtr(false),
							Reasoning:   boolPtr(true),
						},
					},
				},
			}
			_ = json.NewEncoder(w).Encode(resp)

		case r.Method == http.MethodPost && r.URL.Path == "/api/providers/test-batch":
			atomic.AddInt32(&batchCalled, 1)
			errStr := "auth error"
			resp := ProviderTestBatchResponse{
				Results: []ProviderTestResult{
					{Provider: "prov-ok", Valid: true},
					{Provider: "prov-fail", Valid: false, Error: &errStr},
				},
			}
			_ = json.NewEncoder(w).Encode(resp)

		case r.Method == http.MethodGet && r.URL.Path == "/api/synced-available-models":
			atomic.AddInt32(&syncedCalled, 1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"synced": true}`))

		case r.Method == http.MethodGet && r.URL.Path == "/api/provider-models":
			atomic.AddInt32(&provModelsCalls, 1)
			resp := ProviderModelsResponse{
				ModelCompatOverrides: []ModelCompatOverride{
					{ID: "good-model"},
					{ID: "bad-model"},
					{ID: "no-tools-model"}, // should be filtered out by capabilities
				},
			}
			_ = json.NewEncoder(w).Encode(resp)

		case r.Method == http.MethodPatch && r.URL.Path == "/api/provider-models" && r.URL.Query().Get("modelId") == "":
			atomic.AddInt32(&unhideCalls, 1)
			var req PatchProviderModelsBatchRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			if len(req.ModelIDs) != 2 {
				t.Errorf("expected 2 candidate models unhidden, got %d", len(req.ModelIDs))
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok": true}`))

		case r.Method == http.MethodPost && r.URL.Path == "/api/models/test":
			atomic.AddInt32(&modelTests, 1)
			var req ModelTestRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.ModelID == "good-model" {
				_ = json.NewEncoder(w).Encode(ModelTestResponse{
					Status:       "ok",
					LatencyMs:    150,
					ResponseText: "pong",
				})
			} else {
				w.WriteHeader(http.StatusPaymentRequired)
				_ = json.NewEncoder(w).Encode(ModelTestResponse{
					Status:     "error",
					Error:      "quota exhausted",
					StatusCode: 402,
				})
			}

		case r.Method == http.MethodPatch && r.URL.Path == "/api/provider-models" && r.URL.Query().Get("modelId") == "bad-model":
			atomic.AddInt32(&hideCalls, 1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok": true}`))

		case r.Method == http.MethodGet && r.URL.Path == "/api/combos":
			_ = json.NewEncoder(w).Encode([]Combo{})

		case r.Method == http.MethodPost && r.URL.Path == "/api/combos":
			atomic.AddInt32(&comboPosts, 1)
			var c Combo
			_ = json.NewDecoder(r.Body).Decode(&c)
			if len(c.Models) != 1 || c.Models[0].Model != "good-model" || c.Models[0].ProviderID != "prov-ok" {
				t.Errorf("unexpected combo models: %+v", c.Models)
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"success": true}`))

		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	client := NewClient(ts.URL, "test-key", ts.Client())
	client.RetryBaseDelay = 5 * time.Millisecond
	filter := NewModelFilter("combobreak")
	coordinator := NewSyncCoordinator(client, filter)

	report, err := coordinator.Sync(context.Background(), "combobreak", "context-optimized", false, true)
	if err != nil {
		t.Fatalf("unexpected sync error: %v", err)
	}

	if report.TotalProvidersChecked != 2 {
		t.Errorf("expected 2 providers checked, got %d", report.TotalProvidersChecked)
	}
	if report.ProvidersPassed != 1 {
		t.Errorf("expected 1 provider passed, got %d", report.ProvidersPassed)
	}
	if report.TotalModelsTested != 2 {
		t.Errorf("expected 2 models tested, got %d", report.TotalModelsTested)
	}
	if len(report.ModelsApproved) != 1 || report.ModelsApproved[0].Model != "good-model" {
		t.Errorf("unexpected approved models: %+v", report.ModelsApproved)
	}
	if len(report.ModelsFailed) != 1 || report.ModelsFailed[0] != "prov-ok/bad-model" {
		t.Errorf("unexpected failed models: %+v", report.ModelsFailed)
	}
	if report.Action != "created" {
		t.Errorf("expected action 'created', got %s", report.Action)
	}

	if atomic.LoadInt32(&batchCalled) != 1 {
		t.Errorf("expected batchCalled 1, got %d", batchCalled)
	}
	if atomic.LoadInt32(&syncedCalled) != 1 {
		t.Errorf("expected syncedCalled 1, got %d", syncedCalled)
	}
	if atomic.LoadInt32(&provModelsCalls) != 1 {
		t.Errorf("expected provModelsCalls 1, got %d", provModelsCalls)
	}
	if atomic.LoadInt32(&unhideCalls) != 1 {
		t.Errorf("expected unhideCalls 1, got %d", unhideCalls)
	}
	if atomic.LoadInt32(&modelTests) != 2 {
		t.Errorf("expected modelTests 2, got %d", modelTests)
	}
	if atomic.LoadInt32(&hideCalls) != 1 {
		t.Errorf("expected hideCalls 1, got %d", hideCalls)
	}
	if atomic.LoadInt32(&comboPosts) != 1 {
		t.Errorf("expected comboPosts 1, got %d", comboPosts)
	}
}

func TestSyncCoordinator_DryRun(t *testing.T) {
	var comboPosted int32

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			_ = json.NewEncoder(w).Encode(ModelListResponse{})
		case r.Method == http.MethodPost && r.URL.Path == "/api/providers/test-batch":
			_ = json.NewEncoder(w).Encode(ProviderTestBatchResponse{
				Results: []ProviderTestResult{{Provider: "prov", Valid: true}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/synced-available-models":
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && r.URL.Path == "/api/provider-models":
			_ = json.NewEncoder(w).Encode(ProviderModelsResponse{
				Models: []ModelEntry{{ID: "m1"}},
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/provider-models":
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && r.URL.Path == "/api/models/test":
			_ = json.NewEncoder(w).Encode(ModelTestResponse{Status: "ok"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/combos":
			atomic.AddInt32(&comboPosted, 1)
			w.WriteHeader(http.StatusCreated)
		}
	}))
	defer ts.Close()

	client := NewClient(ts.URL, "key", ts.Client())
	client.RetryBaseDelay = 5 * time.Millisecond
	filter := NewModelFilter("combobreak")
	coordinator := NewSyncCoordinator(client, filter)

	report, err := coordinator.Sync(context.Background(), "combobreak", "priority", true, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if report.Action != "dry-run" {
		t.Errorf("expected action 'dry-run', got %s", report.Action)
	}
	if atomic.LoadInt32(&comboPosted) != 0 {
		t.Errorf("expected no combo POST in dry-run mode, got %d", comboPosted)
	}
}

func TestSyncCoordinator_AllModelsFailed_PreservesCombo(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			_ = json.NewEncoder(w).Encode(ModelListResponse{})
		case r.Method == http.MethodPost && r.URL.Path == "/api/providers/test-batch":
			_ = json.NewEncoder(w).Encode(ProviderTestBatchResponse{
				Results: []ProviderTestResult{{Provider: "prov", Valid: true}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/synced-available-models":
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && r.URL.Path == "/api/provider-models":
			_ = json.NewEncoder(w).Encode(ProviderModelsResponse{
				Models: []ModelEntry{{ID: "m1"}},
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/provider-models":
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && r.URL.Path == "/api/models/test":
			_ = json.NewEncoder(w).Encode(ModelTestResponse{Status: "error", Error: "quota exceeded"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/combos":
			t.Errorf("combos endpoint should not be invoked when all models fail")
		}
	}))
	defer ts.Close()

	client := NewClient(ts.URL, "key", ts.Client())
	client.RetryBaseDelay = 5 * time.Millisecond
	filter := NewModelFilter("combobreak")
	coordinator := NewSyncCoordinator(client, filter)

	report, err := coordinator.Sync(context.Background(), "combobreak", "priority", false, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if report.Action != "skipped" {
		t.Errorf("expected action 'skipped', got %s", report.Action)
	}
	if len(report.ModelsApproved) != 0 {
		t.Errorf("expected 0 approved models, got %d", len(report.ModelsApproved))
	}
}

func TestSyncCoordinator_IncrementalUpdatesPerModel(t *testing.T) {
	var (
		comboCreated int32
		comboUpdated int32
	)

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			_ = json.NewEncoder(w).Encode(ModelListResponse{})
		case r.Method == http.MethodPost && r.URL.Path == "/api/providers/test-batch":
			_ = json.NewEncoder(w).Encode(ProviderTestBatchResponse{
				Results: []ProviderTestResult{{Provider: "prov-a", Valid: true}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/synced-available-models":
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && r.URL.Path == "/api/provider-models":
			_ = json.NewEncoder(w).Encode(ProviderModelsResponse{
				Models: []ModelEntry{{ID: "model-1"}, {ID: "model-2"}},
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/provider-models":
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && r.URL.Path == "/api/models/test":
			_ = json.NewEncoder(w).Encode(ModelTestResponse{Status: "ok"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/combos":
			_ = json.NewEncoder(w).Encode([]Combo{})
		case r.Method == http.MethodPost && r.URL.Path == "/api/combos":
			atomic.AddInt32(&comboCreated, 1)
			var c Combo
			_ = json.NewDecoder(r.Body).Decode(&c)
			if len(c.Models) != 1 || c.Models[0].Model != "model-1" {
				t.Errorf("expected combo created with 1st model 'model-1', got %+v", c.Models)
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "combobreak"})
		case r.Method == http.MethodPut && r.URL.Path == "/api/combos/combobreak":
			atomic.AddInt32(&comboUpdated, 1)
			var c Combo
			_ = json.NewDecoder(r.Body).Decode(&c)
			if len(c.Models) != 2 || c.Models[1].Model != "model-2" {
				t.Errorf("expected combo updated with 2 models including 'model-2', got %+v", c.Models)
			}
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	client := NewClient(ts.URL, "test-key", ts.Client())
	client.RetryBaseDelay = 5 * time.Millisecond
	filter := NewModelFilter("combobreak")
	coordinator := NewSyncCoordinator(client, filter)

	report, err := coordinator.Sync(context.Background(), "combobreak", "priority", false, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if report.Action != "updated" {
		t.Errorf("expected action 'updated', got %q", report.Action)
	}
	if len(report.ModelsApproved) != 2 {
		t.Errorf("expected 2 approved models, got %d", len(report.ModelsApproved))
	}
	if atomic.LoadInt32(&comboCreated) != 1 {
		t.Errorf("expected combo to be created upon 1st discovery, got %d calls", comboCreated)
	}
	if atomic.LoadInt32(&comboUpdated) != 1 {
		t.Errorf("expected combo to be updated upon 2nd discovery, got %d calls", comboUpdated)
	}
}

func TestSyncCoordinator_RemovesFailedExistingModel(t *testing.T) {
	var comboUpdated int32

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			_ = json.NewEncoder(w).Encode(ModelListResponse{})
		case r.Method == http.MethodPost && r.URL.Path == "/api/providers/test-batch":
			_ = json.NewEncoder(w).Encode(ProviderTestBatchResponse{
				Results: []ProviderTestResult{{Provider: "prov-a", Valid: true}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/synced-available-models":
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && r.URL.Path == "/api/provider-models":
			_ = json.NewEncoder(w).Encode(ProviderModelsResponse{
				Models: []ModelEntry{{ID: "broken-model"}, {ID: "good-model"}},
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/provider-models":
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && r.URL.Path == "/api/models/test":
			var req ModelTestRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.ModelID == "broken-model" {
				_ = json.NewEncoder(w).Encode(ModelTestResponse{Status: "error", Error: "quota depleted"})
			} else {
				_ = json.NewEncoder(w).Encode(ModelTestResponse{Status: "ok"})
			}
		case r.Method == http.MethodGet && r.URL.Path == "/api/combos":
			// Existing combo has both models
			_ = json.NewEncoder(w).Encode([]Combo{
				{
					ID:   "combobreak",
					Name: "combobreak",
					Models: []ComboStep{
						{Model: "broken-model", ProviderID: "prov-a"},
						{Model: "preserved-model", ProviderID: "prov-other"},
					},
				},
			})
		case r.Method == http.MethodPut && r.URL.Path == "/api/combos/combobreak":
			atomic.AddInt32(&comboUpdated, 1)
			var c Combo
			_ = json.NewDecoder(r.Body).Decode(&c)
			// On 1st update: broken-model is removed, preserved-model remains
			// On 2nd update: good-model is added
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	client := NewClient(ts.URL, "test-key", ts.Client())
	client.RetryBaseDelay = 5 * time.Millisecond
	filter := NewModelFilter("combobreak")
	coordinator := NewSyncCoordinator(client, filter)

	report, err := coordinator.Sync(context.Background(), "combobreak", "priority", false, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if report.Action != "updated" {
		t.Errorf("expected action 'updated', got %q", report.Action)
	}
	if len(report.ModelsFailed) != 1 || report.ModelsFailed[0] != "prov-a/broken-model" {
		t.Errorf("unexpected failed models: %+v", report.ModelsFailed)
	}
	// Models remaining: preserved-model + good-model = 2
	if len(report.ModelsApproved) != 2 {
		t.Errorf("expected 2 approved models in combo, got %d: %+v", len(report.ModelsApproved), report.ModelsApproved)
	}
	// comboUpdated should have been called twice: 1 for removal of broken-model, 1 for addition of good-model
	if atomic.LoadInt32(&comboUpdated) != 2 {
		t.Errorf("expected 2 incremental PUT calls to combo, got %d", comboUpdated)
	}
}

func TestSyncCoordinator_MinContextFilterPruneAndSort(t *testing.T) {
	var (
		lastSavedModels []ComboStep
		testedModels    []string
	)

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			resp := ModelListResponse{
				Data: []ModelEntry{
					{
						ID:            "prov-a/tiny-existing",
						ContextLength: 8192,
						Capabilities: &ModelCapabilities{
							ToolCalling: boolPtr(true),
							Reasoning:   boolPtr(true),
						},
					},
					{
						ID:            "prov-a/small-new",
						ContextLength: 32768,
						Capabilities: &ModelCapabilities{
							ToolCalling: boolPtr(true),
							Reasoning:   boolPtr(true),
						},
					},
					{
						ID:            "prov-a/medium-128k",
						ContextLength: 131072,
						Capabilities: &ModelCapabilities{
							ToolCalling: boolPtr(true),
							Reasoning:   boolPtr(true),
						},
					},
					{
						ID:            "prov-a/huge-1m",
						ContextLength: 1048576,
						Capabilities: &ModelCapabilities{
							ToolCalling: boolPtr(true),
							Reasoning:   boolPtr(true),
						},
					},
					{
						ID:            "prov-a/unknown-ctx",
						ContextLength: 0,
						Capabilities: &ModelCapabilities{
							ToolCalling: boolPtr(true),
							Reasoning:   boolPtr(true),
						},
					},
				},
			}
			_ = json.NewEncoder(w).Encode(resp)

		case r.Method == http.MethodPost && r.URL.Path == "/api/providers/test-batch":
			_ = json.NewEncoder(w).Encode(ProviderTestBatchResponse{
				Results: []ProviderTestResult{{Provider: "prov-a", Valid: true}},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/api/synced-available-models":
			w.WriteHeader(http.StatusOK)

		case r.Method == http.MethodGet && r.URL.Path == "/api/provider-models":
			_ = json.NewEncoder(w).Encode(ProviderModelsResponse{
				Models: []ModelEntry{
					{ID: "small-new"},
					{ID: "unknown-ctx"},
					{ID: "medium-128k"},
					{ID: "huge-1m"},
				},
			})

		case r.Method == http.MethodPatch && r.URL.Path == "/api/provider-models":
			w.WriteHeader(http.StatusOK)

		case r.Method == http.MethodPost && r.URL.Path == "/api/models/test":
			var req ModelTestRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			testedModels = append(testedModels, req.ModelID)
			_ = json.NewEncoder(w).Encode(ModelTestResponse{Status: "ok"})

		case r.Method == http.MethodGet && r.URL.Path == "/api/combos":
			_ = json.NewEncoder(w).Encode([]Combo{
				{
					ID:   "combobreak",
					Name: "combobreak",
					Models: []ComboStep{
						{Model: "tiny-existing", ProviderID: "prov-a"},
						{Model: "medium-128k", ProviderID: "prov-a"},
					},
				},
			})

		case r.Method == http.MethodPut && r.URL.Path == "/api/combos/combobreak":
			var c Combo
			_ = json.NewDecoder(r.Body).Decode(&c)
			lastSavedModels = c.Models
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})

		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	client := NewClient(ts.URL, "test-key", ts.Client())
	client.RetryBaseDelay = 5 * time.Millisecond
	filter := NewModelFilter("combobreak").WithMinContext(131072)
	coordinator := NewSyncCoordinator(client, filter)

	report, err := coordinator.Sync(context.Background(), "combobreak", "context-optimized", false, true)
	if err != nil {
		t.Fatalf("unexpected sync error: %v", err)
	}

	// small-new (32k) must not have been tested at all
	for _, id := range testedModels {
		if id == "small-new" {
			t.Errorf("small-new should have been filtered out before testing")
		}
	}

	// Final combo should have pruned tiny-existing (8k) and sorted: huge-1m (1M), medium-128k (128k), unknown-ctx (0)
	wantOrder := []string{"huge-1m", "medium-128k", "unknown-ctx"}
	if len(lastSavedModels) != len(wantOrder) {
		t.Fatalf("expected %d models in final combo, got %d: %+v", len(wantOrder), len(lastSavedModels), lastSavedModels)
	}
	for i, want := range wantOrder {
		if lastSavedModels[i].Model != want {
			t.Errorf("position %d: expected %q, got %q (full: %+v)", i, want, lastSavedModels[i].Model, lastSavedModels)
		}
	}
	if len(report.ModelsApproved) != len(wantOrder) {
		t.Errorf("expected %d approved models in report, got %d", len(wantOrder), len(report.ModelsApproved))
	}
}

func TestSyncCoordinator_DeduplicatePruneCapabilitiesAndPrefixMatch(t *testing.T) {
	var lastSavedModels []ComboStep

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			// Raw JSON so we also exercise max_input_tokens fallback unmarshaling
			_, _ = w.Write([]byte(`{
				"data": [
					{
						"id": "cohere/rerank-v3.5",
						"max_input_tokens": 4096,
						"capabilities": {"tool_calling": false, "reasoning": false}
					},
					{
						"id": "gemini/no-reasoning-1m",
						"context_length": 1048576,
						"capabilities": {"tool_calling": true, "reasoning": false}
					},
					{
						"id": "gemini/good-flash",
						"context_length": 1048576,
						"capabilities": {"tool_calling": true, "reasoning": true}
					},
					{
						"id": "gemini/broken-flash",
						"context_length": 262144,
						"capabilities": {"tool_calling": true, "reasoning": true}
					}
				]
			}`))

		case r.Method == http.MethodPost && r.URL.Path == "/api/providers/test-batch":
			_ = json.NewEncoder(w).Encode(ProviderTestBatchResponse{
				Results: []ProviderTestResult{{Provider: "gemini", Valid: true}},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/api/synced-available-models":
			w.WriteHeader(http.StatusOK)

		case r.Method == http.MethodGet && r.URL.Path == "/api/provider-models":
			_ = json.NewEncoder(w).Encode(ProviderModelsResponse{
				Models: []ModelEntry{
					{ID: "good-flash"},
					{ID: "broken-flash"},
				},
			})

		case r.Method == http.MethodPatch && r.URL.Path == "/api/provider-models":
			w.WriteHeader(http.StatusOK)

		case r.Method == http.MethodPost && r.URL.Path == "/api/models/test":
			var req ModelTestRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.ModelID == "broken-flash" {
				_ = json.NewEncoder(w).Encode(ModelTestResponse{Status: "error", StatusCode: 500, Error: "boom"})
				return
			}
			_ = json.NewEncoder(w).Encode(ModelTestResponse{Status: "ok"})

		case r.Method == http.MethodGet && r.URL.Path == "/api/combos":
			_ = json.NewEncoder(w).Encode([]Combo{
				{
					ID:   "combobreak",
					Name: "combobreak",
					Models: []ComboStep{
						{Model: "gemini/good-flash", ProviderID: "gemini"},
						{Model: "gemini/good-flash", ProviderID: "gemini"},
						{Model: "good-flash", ProviderID: "gemini"},
						{Model: "gemini/broken-flash", ProviderID: "gemini"},
						{Model: "gemini/no-reasoning-1m", ProviderID: "gemini"},
						{Model: "cohere/rerank-v3.5", ProviderID: "openrouter"},
					},
				},
			})

		case r.Method == http.MethodPut && r.URL.Path == "/api/combos/combobreak":
			var c Combo
			_ = json.NewDecoder(r.Body).Decode(&c)
			lastSavedModels = c.Models
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})

		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	client := NewClient(ts.URL, "test-key", ts.Client())
	client.RetryBaseDelay = 5 * time.Millisecond
	filter := NewModelFilter("combobreak").WithMinContext(131072)
	coordinator := NewSyncCoordinator(client, filter)

	report, err := coordinator.Sync(context.Background(), "combobreak", "context-optimized", false, true)
	if err != nil {
		t.Fatalf("unexpected sync error: %v", err)
	}

	if len(lastSavedModels) != 1 {
		t.Fatalf("expected exactly 1 model left in combo, got %d: %+v", len(lastSavedModels), lastSavedModels)
	}
	if lastSavedModels[0].Model != "gemini/good-flash" || lastSavedModels[0].ProviderID != "gemini" {
		t.Errorf("unexpected remaining step: %+v", lastSavedModels[0])
	}
	if len(report.ModelsApproved) != 1 {
		t.Errorf("expected 1 approved model in report, got %d", len(report.ModelsApproved))
	}
}

func TestSyncCoordinator_ChatProbeRejectsPaidBalanceAndEmpty(t *testing.T) {
	var (
		lastSavedModels []ComboStep
		hiddenModels    []string
		probedModels    []string
	)

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			_ = json.NewEncoder(w).Encode(ModelListResponse{Data: []ModelEntry{}})

		case r.Method == http.MethodPost && r.URL.Path == "/api/providers/test-batch":
			_ = json.NewEncoder(w).Encode(ProviderTestBatchResponse{
				Results: []ProviderTestResult{{Provider: "pollinations", Valid: true}},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/api/synced-available-models":
			w.WriteHeader(http.StatusOK)

		case r.Method == http.MethodGet && r.URL.Path == "/api/provider-models":
			_ = json.NewEncoder(w).Encode(ProviderModelsResponse{
				Models: []ModelEntry{
					{ID: "openai/gpt-oss-20b"},
					{ID: "empty-output-model"},
					{ID: "truly-free-model"},
				},
			})

		case r.Method == http.MethodPatch && r.URL.Path == "/api/provider-models":
			if mid := r.URL.Query().Get("modelId"); mid != "" {
				hiddenModels = append(hiddenModels, mid)
			}
			w.WriteHeader(http.StatusOK)

		case r.Method == http.MethodPost && r.URL.Path == "/api/models/test":
			// All three pass the tiny 5-token ping test
			_ = json.NewEncoder(w).Encode(ModelTestResponse{Status: "ok", LatencyMs: 120, ResponseText: "pong"})

		case r.Method == http.MethodPost && r.URL.Path == "/v1/chat/completions":
			var req ChatCompletionRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("failed to decode chat probe request: %v", err)
			}
			probedModels = append(probedModels, req.Model)

			// Verify substantial padding and tool definition were sent in a single user message (~4096 tokens -> >= 15000 chars)
			if len(req.Messages) != 1 || req.Messages[0].Role != "user" || len(req.Messages[0].Content) < 15000 {
				t.Errorf("expected padded user prompt for %s, got messages=%d len=%d", req.Model, len(req.Messages), len(req.Messages[0].Content))
			}
			if len(req.Tools) != 1 || req.Tools[0].Function.Name != probeToolName {
				t.Errorf("expected %s tool in probe request for %s, got %+v", probeToolName, req.Model, req.Tools)
			}

			switch req.Model {
			case "pollinations/openai/gpt-oss-20b":
				// Simulate Pollinations returning HTTP 200 with paid-balance notice in content
				_ = json.NewEncoder(w).Encode(ChatCompletionResponse{
					Choices: []ChatCompletionChoice{{
						Message: ChatMessage{
							Role:    "assistant",
							Content: "This model uses the paid balance only. This request needs about $0.0029 available. That is more than your paid balance.",
						},
					}},
				})
			case "pollinations/empty-output-model":
				_ = json.NewEncoder(w).Encode(ChatCompletionResponse{
					Choices: []ChatCompletionChoice{{
						Message: ChatMessage{Role: "assistant", Content: ""},
					}},
				})
			case "pollinations/truly-free-model":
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
			default:
				w.WriteHeader(http.StatusBadRequest)
			}

		case r.Method == http.MethodGet && r.URL.Path == "/api/combos":
			_ = json.NewEncoder(w).Encode([]Combo{
				{
					ID:   "combobreak",
					Name: "combobreak",
					Models: []ComboStep{
						{Model: "openai/gpt-oss-20b", ProviderID: "pollinations"},
					},
				},
			})

		case r.Method == http.MethodPut && r.URL.Path == "/api/combos/combobreak":
			var c Combo
			_ = json.NewDecoder(r.Body).Decode(&c)
			lastSavedModels = c.Models
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})

		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	client := NewClient(ts.URL, "test-key", ts.Client())
	client.RetryBaseDelay = 5 * time.Millisecond
	filter := NewModelFilter("combobreak")
	coordinator := NewSyncCoordinator(client, filter).WithProbeTokens(4096)

	report, err := coordinator.Sync(context.Background(), "combobreak", "context-optimized", false, true)
	if err != nil {
		t.Fatalf("unexpected sync error: %v", err)
	}

	if len(probedModels) != 3 {
		t.Errorf("expected 3 chat probes, got %d: %+v", len(probedModels), probedModels)
	}
	if len(hiddenModels) != 2 {
		t.Errorf("expected 2 failed models hidden, got %d: %+v", len(hiddenModels), hiddenModels)
	}
	if len(lastSavedModels) != 1 || lastSavedModels[0].Model != "truly-free-model" {
		t.Fatalf("expected only truly-free-model in final combo, got: %+v", lastSavedModels)
	}
	if len(report.ModelsApproved) != 1 || len(report.ModelsFailed) != 2 {
		t.Errorf("expected 1 approved and 2 failed, got approved=%d failed=%d", len(report.ModelsApproved), len(report.ModelsFailed))
	}
}

func TestSyncCoordinator_ConcurrentModelTesting(t *testing.T) {
	var (
		inFlight    int32
		maxInFlight int32
		testedCount int32
	)

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			_ = json.NewEncoder(w).Encode(ModelListResponse{Data: []ModelEntry{}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/providers/test-batch":
			_ = json.NewEncoder(w).Encode(ProviderTestBatchResponse{
				Results: []ProviderTestResult{{Provider: "nvidia", Valid: true}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/synced-available-models":
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && r.URL.Path == "/api/provider-models":
			_ = json.NewEncoder(w).Encode(ProviderModelsResponse{
				Models: []ModelEntry{
					{ID: "m1"}, {ID: "m2"}, {ID: "m3"}, {ID: "m4"},
					{ID: "m5"}, {ID: "m6"}, {ID: "m7"}, {ID: "m8"},
				},
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/provider-models":
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && r.URL.Path == "/api/models/test":
			cur := atomic.AddInt32(&inFlight, 1)
			for {
				prev := atomic.LoadInt32(&maxInFlight)
				if cur <= prev || atomic.CompareAndSwapInt32(&maxInFlight, prev, cur) {
					break
				}
			}
			time.Sleep(40 * time.Millisecond)
			atomic.AddInt32(&inFlight, -1)
			atomic.AddInt32(&testedCount, 1)

			var req ModelTestRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.ModelID == "m2" || req.ModelID == "m4" {
				_ = json.NewEncoder(w).Encode(ModelTestResponse{Status: "error", Error: "quota"})
				return
			}
			_ = json.NewEncoder(w).Encode(ModelTestResponse{Status: "ok", LatencyMs: 40, ResponseText: "pong"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/combos":
			_ = json.NewEncoder(w).Encode([]Combo{})
		case r.Method == http.MethodPost && r.URL.Path == "/api/combos":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "combobreak"})
		case r.Method == http.MethodPut && r.URL.Path == "/api/combos/combobreak":
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	client := NewClient(ts.URL, "test-key", ts.Client())
	filter := NewModelFilter("combobreak")
	coordinator := NewSyncCoordinator(client, filter).WithConcurrency(4)

	report, err := coordinator.Sync(context.Background(), "combobreak", "context-optimized", false, false)
	if err != nil {
		t.Fatalf("unexpected sync error: %v", err)
	}

	if got := atomic.LoadInt32(&testedCount); got != 8 {
		t.Errorf("expected 8 tested models, got %d", got)
	}
	if peak := atomic.LoadInt32(&maxInFlight); peak < 2 || peak > 4 {
		t.Errorf("expected max concurrent in-flight tests in [2..4], got %d", peak)
	}
	if report.TotalModelsTested != 8 || len(report.ModelsApproved) != 6 || len(report.ModelsFailed) != 2 {
		t.Errorf("unexpected report counts: tested=%d approved=%d failed=%d",
			report.TotalModelsTested, len(report.ModelsApproved), len(report.ModelsFailed))
	}
}

func TestSyncCoordinator_DiscoversSyncedAvailableModels(t *testing.T) {
	var savedCombo Combo

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			_ = json.NewEncoder(w).Encode(ModelListResponse{Data: []ModelEntry{}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/providers/test-batch":
			_ = json.NewEncoder(w).Encode(ProviderTestBatchResponse{
				Results: []ProviderTestResult{{Provider: "kiro", Valid: true}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/synced-available-models":
			_, _ = w.Write([]byte(`{
				"authoritative": true,
				"models": [
					{"id": "auto", "inputTokenLimit": 1000000},
					{"id": "tiny-ctx", "inputTokenLimit": 32000}
				]
			}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/provider-models":
			// Simulates providers like kiro/cohere/llmgateway where provider-models returns empty models
			_ = json.NewEncoder(w).Encode(ProviderModelsResponse{Models: []ModelEntry{}})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/provider-models":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/models/test":
			_ = json.NewEncoder(w).Encode(ModelTestResponse{Status: "ok", LatencyMs: 50, ResponseText: "pong"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/combos":
			_ = json.NewEncoder(w).Encode([]Combo{})
		case r.Method == http.MethodPost && r.URL.Path == "/api/combos":
			_ = json.NewDecoder(r.Body).Decode(&savedCombo)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "combobreak"})
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	client := NewClient(ts.URL, "test-key", ts.Client())
	filter := NewModelFilter("combobreak").WithMinContext(128000).WithRequireReasoning(false)
	coordinator := NewSyncCoordinator(client, filter)

	report, err := coordinator.Sync(context.Background(), "combobreak", "context-optimized", false, false)
	if err != nil {
		t.Fatalf("unexpected sync error: %v", err)
	}

	if report.TotalModelsTested != 1 {
		t.Fatalf("expected 1 model tested (tiny-ctx filtered by inputTokenLimit), got %d", report.TotalModelsTested)
	}
	if len(savedCombo.Models) != 1 || savedCombo.Models[0].Model != "auto" || savedCombo.Models[0].ProviderID != "kiro" {
		t.Fatalf("expected synced model kiro/auto in saved combo, got %+v", savedCombo.Models)
	}
}

func TestSyncCoordinator_ImportsRemoteModelsPerConnection(t *testing.T) {
	var (
		mu             sync.Mutex
		callOrder      []string
		importCalls    int32
		provModelsGets int32
	)

	recordCall := func(step string) {
		mu.Lock()
		callOrder = append(callOrder, step)
		mu.Unlock()
	}

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			_ = json.NewEncoder(w).Encode(ModelListResponse{Data: []ModelEntry{}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/providers/test-batch":
			_ = json.NewEncoder(w).Encode(ProviderTestBatchResponse{
				Results: []ProviderTestResult{
					{Provider: "openrouter", ConnectionID: "conn-1", Valid: true},
					{Provider: "openrouter", ConnectionID: "conn-2", Valid: true},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/providers/conn-1/sync-models":
			if r.URL.Query().Get("mode") != "import" {
				t.Errorf("expected mode=import, got %q", r.URL.Query().Get("mode"))
			}
			atomic.AddInt32(&importCalls, 1)
			recordCall("import:conn-1")
			_ = json.NewEncoder(w).Encode(ProviderSyncModelsResponse{
				OK:                   true,
				Provider:             "openrouter",
				SyncedModels:         1,
				AvailableModelsCount: 1,
				ImportedCount:        1,
				AddedModelIDs:        []string{"remote-new:free"},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/providers/conn-2/sync-models":
			if r.URL.Query().Get("mode") != "import" {
				t.Errorf("expected mode=import, got %q", r.URL.Query().Get("mode"))
			}
			atomic.AddInt32(&importCalls, 1)
			recordCall("import:conn-2")
			// Simulate one failing connection import — sync should still proceed
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"upstream listing unsupported"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/synced-available-models":
			recordCall("synced-available-models")
			_ = json.NewEncoder(w).Encode(SyncedAvailableModelsResponse{
				Authoritative: true,
				Models:        []ModelEntry{{ID: "remote-new:free", ContextLength: 131072}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/provider-models":
			atomic.AddInt32(&provModelsGets, 1)
			recordCall("provider-models")
			_ = json.NewEncoder(w).Encode(ProviderModelsResponse{Models: []ModelEntry{}})
		case r.Method == http.MethodPatch && r.URL.Path == "/api/provider-models":
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		case r.Method == http.MethodPost && r.URL.Path == "/api/models/test":
			_ = json.NewEncoder(w).Encode(ModelTestResponse{Status: "ok", LatencyMs: 40, ResponseText: "pong"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/combos":
			_ = json.NewEncoder(w).Encode([]Combo{})
		case r.Method == http.MethodPost && r.URL.Path == "/api/combos":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "combobreak"})
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	client := NewClient(ts.URL, "test-key", ts.Client())
	client.RetryBaseDelay = 5 * time.Millisecond
	filter := NewModelFilter("combobreak").WithMinContext(128000).WithRequireReasoning(false)
	coordinator := NewSyncCoordinator(client, filter)

	// Normal run: should import both connections before fetching synced/provider models, and process provider once
	report, err := coordinator.Sync(context.Background(), "combobreak", "context-optimized", false, false)
	if err != nil {
		t.Fatalf("unexpected sync error: %v", err)
	}
	if atomic.LoadInt32(&importCalls) != 2 {
		t.Fatalf("expected 2 remote import calls, got %d", importCalls)
	}
	if atomic.LoadInt32(&provModelsGets) != 1 {
		t.Fatalf("expected provider to be processed once across 2 connections, got %d", provModelsGets)
	}
	if len(callOrder) < 4 || callOrder[0] != "import:conn-1" || callOrder[1] != "import:conn-2" || callOrder[2] != "synced-available-models" || callOrder[3] != "provider-models" {
		t.Fatalf("unexpected call order: %v", callOrder)
	}
	if len(report.ModelsApproved) != 1 || report.ModelsApproved[0].Model != "remote-new:free" {
		t.Fatalf("expected remote-new:free approved, got %+v", report.ModelsApproved)
	}

	// Dry-run: should skip remote import calls
	atomic.StoreInt32(&importCalls, 0)
	dryReport, err := coordinator.Sync(context.Background(), "combobreak", "context-optimized", true, false)
	if err != nil {
		t.Fatalf("unexpected dry-run error: %v", err)
	}
	if dryReport.Action != "dry-run" {
		t.Fatalf("expected dry-run action, got %q", dryReport.Action)
	}
	if atomic.LoadInt32(&importCalls) != 0 {
		t.Fatalf("expected 0 import calls during dry-run, got %d", importCalls)
	}
}

func TestSyncCoordinator_PrunesAndExcludesLowMaxOutputTokens(t *testing.T) {
	var testedModels []string
	var lastSavedCombo Combo

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			resp := ModelListResponse{
				Object: "list",
				Data: []ModelEntry{
					{
						ID:              "openrouter/openrouter/free",
						ContextLength:   200000,
						MaxOutputTokens: 8000,
						Capabilities:    &ModelCapabilities{ToolCalling: boolPtr(true), Reasoning: boolPtr(true)},
					},
					{
						ID:              "openrouter/recursive/flint-v1.1:free",
						ContextLength:   262144,
						MaxOutputTokens: 65536,
						Capabilities:    &ModelCapabilities{ToolCalling: boolPtr(true), Reasoning: boolPtr(true)},
					},
					{
						ID:              "openrouter/small-out:free",
						ContextLength:   200000,
						MaxOutputTokens: 4096,
						Capabilities:    &ModelCapabilities{ToolCalling: boolPtr(true), Reasoning: boolPtr(true)},
					},
				},
			}
			_ = json.NewEncoder(w).Encode(resp)

		case r.Method == http.MethodPost && r.URL.Path == "/api/providers/test-batch":
			_ = json.NewEncoder(w).Encode(ProviderTestBatchResponse{
				Results: []ProviderTestResult{
					{Provider: "openrouter", Valid: true},
				},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/api/combos":
			_ = json.NewEncoder(w).Encode([]Combo{
				{
					ID:       "combo-1",
					Name:     "combobreak",
					Strategy: "context-optimized",
					Models: []ComboStep{
						{Model: "openrouter/free", ProviderID: "openrouter"},
						{Model: "recursive/flint-v1.1:free", ProviderID: "openrouter"},
					},
				},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/api/synced-available-models":
			_, _ = w.Write([]byte(`{"models":[]}`))

		case r.Method == http.MethodGet && r.URL.Path == "/api/provider-models":
			_ = json.NewEncoder(w).Encode(ProviderModelsResponse{
				Models: []ModelEntry{
					{ID: "openrouter/free"},
					{ID: "recursive/flint-v1.1:free"},
					{ID: "small-out:free"},
				},
			})

		case r.Method == http.MethodPatch && r.URL.Path == "/api/provider-models":
			_, _ = w.Write([]byte(`{"ok":true}`))

		case r.Method == http.MethodPost && r.URL.Path == "/api/models/test":
			var req ModelTestRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			testedModels = append(testedModels, req.ModelID)
			_ = json.NewEncoder(w).Encode(ModelTestResponse{Status: "ok", LatencyMs: 50, ResponseText: "pong"})

		case r.Method == http.MethodPut && r.URL.Path == "/api/combos/combo-1":
			_ = json.NewDecoder(r.Body).Decode(&lastSavedCombo)
			_, _ = w.Write([]byte(`{"ok":true}`))

		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	client := NewClient(ts.URL, "key", ts.Client())
	filter := NewModelFilter("combobreak").WithMinContext(128000).WithMinOutput(16384)
	coordinator := NewSyncCoordinator(client, filter)

	report, err := coordinator.Sync(context.Background(), "combobreak", "context-optimized", false, true)
	if err != nil {
		t.Fatalf("unexpected sync error: %v", err)
	}

	if len(testedModels) != 1 || testedModels[0] != "recursive/flint-v1.1:free" {
		t.Fatalf("expected only recursive/flint-v1.1:free to be tested, got %v", testedModels)
	}
	if len(report.ModelsApproved) != 1 || report.ModelsApproved[0].Model != "recursive/flint-v1.1:free" {
		t.Fatalf("expected openrouter/free to be pruned and only recursive/flint-v1.1:free approved, got %+v", report.ModelsApproved)
	}
	if len(lastSavedCombo.Models) != 1 || lastSavedCombo.Models[0].Model != "recursive/flint-v1.1:free" {
		t.Fatalf("expected saved combo to contain only recursive/flint-v1.1:free, got %+v", lastSavedCombo.Models)
	}
}

func TestSyncCoordinator_UpdatesStrategyWhenUnchangedModels(t *testing.T) {
	var (
		putCount       int
		lastSavedCombo Combo
	)

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			_ = json.NewEncoder(w).Encode(ModelListResponse{
				Data: []ModelEntry{
					{
						ID:              "openrouter/good-model:free",
						ContextLength:   200000,
						MaxOutputTokens: 32768,
						Capabilities:    &ModelCapabilities{ToolCalling: boolPtr(true), Reasoning: boolPtr(true)},
					},
				},
			})

		case r.Method == http.MethodPost && r.URL.Path == "/api/providers/test-batch":
			_ = json.NewEncoder(w).Encode(ProviderTestBatchResponse{
				Results: []ProviderTestResult{
					{Provider: "openrouter", Valid: true},
				},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/api/combos":
			_ = json.NewEncoder(w).Encode([]Combo{
				{
					ID:       "combo-1",
					Name:     "combobreak",
					Strategy: "context-optimized",
					Models: []ComboStep{
						{Model: "good-model:free", ProviderID: "openrouter"},
					},
				},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/api/synced-available-models":
			_, _ = w.Write([]byte(`{"models":[]}`))

		case r.Method == http.MethodGet && r.URL.Path == "/api/provider-models":
			_ = json.NewEncoder(w).Encode(ProviderModelsResponse{
				Models: []ModelEntry{
					{ID: "good-model:free"},
				},
			})

		case r.Method == http.MethodPatch && r.URL.Path == "/api/provider-models":
			_, _ = w.Write([]byte(`{"ok":true}`))

		case r.Method == http.MethodPost && r.URL.Path == "/api/models/test":
			_ = json.NewEncoder(w).Encode(ModelTestResponse{Status: "ok", LatencyMs: 50, ResponseText: "pong"})

		case r.Method == http.MethodPut && r.URL.Path == "/api/combos/combo-1":
			putCount++
			_ = json.NewDecoder(r.Body).Decode(&lastSavedCombo)
			_, _ = w.Write([]byte(`{"ok":true}`))

		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	client := NewClient(ts.URL, "key", ts.Client())
	filter := NewModelFilter("combobreak").WithMinContext(128000).WithMinOutput(16384)
	coordinator := NewSyncCoordinator(client, filter)

	report, err := coordinator.Sync(context.Background(), "combobreak", "least-used", false, true)
	if err != nil {
		t.Fatalf("unexpected sync error: %v", err)
	}

	if putCount != 1 {
		t.Fatalf("expected combo PUT to update strategy, got %d PUT calls", putCount)
	}
	if lastSavedCombo.Strategy != "least-used" {
		t.Fatalf("expected saved strategy least-used, got %q", lastSavedCombo.Strategy)
	}
	if report.Action != "updated" {
		t.Fatalf("expected action updated, got %q", report.Action)
	}
}
