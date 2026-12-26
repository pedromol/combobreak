package omniroute

import (
	"context"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
)

// SyncReport summarizes the results of a sync operation
type SyncReport struct {
	TotalProvidersChecked int
	ProvidersPassed       int
	TotalModelsTested     int
	ModelsApproved        []ComboStep
	ModelsFailed          []string
	Action                string
}

// SyncCoordinator orchestrates provider testing, model testing, and combo upserts
type SyncCoordinator struct {
	Client      *Client
	Filter      *ModelFilter
	ProbeTokens int
	Concurrency int
}

// NewSyncCoordinator creates a new coordinator
func NewSyncCoordinator(client *Client, filter *ModelFilter) *SyncCoordinator {
	return &SyncCoordinator{
		Client:      client,
		Filter:      filter,
		Concurrency: 1,
	}
}

// WithProbeTokens configures the approximate input token count for the secondary
// /v1/chat/completions probe after /api/models/test succeeds (0 disables the probe).
func (sc *SyncCoordinator) WithProbeTokens(probeTokens int) *SyncCoordinator {
	sc.ProbeTokens = probeTokens
	return sc
}

// WithConcurrency configures the number of parallel workers used to test models per provider.
// Values < 1 default to 1 (sequential).
func (sc *SyncCoordinator) WithConcurrency(workers int) *SyncCoordinator {
	if workers < 1 {
		workers = 1
	}
	sc.Concurrency = workers
	return sc
}

// Sync runs the full dynamic synchronization pipeline
func (sc *SyncCoordinator) Sync(ctx context.Context, comboName, strategy string, dryRun, verbose bool) (*SyncReport, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	report := &SyncReport{
		Action: "none",
	}

	// 1. Fetch catalog from /v1/models to build capability, context & output-limit index
	catalogMap := make(map[string]ModelEntry)
	contextMap := make(map[string]int64)
	outputMap := make(map[string]int64)
	catalogModels, err := sc.Client.GetModels(ctx)
	if err != nil {
		log.Printf("[WARN] Unable to fetch /v1/models catalog (%v); capability checks will rely on provider metadata.", err)
	} else {
		for _, m := range catalogModels {
			idLower := strings.ToLower(m.ID)
			catalogMap[idLower] = m
			if m.ContextLength > 0 {
				contextMap[idLower] = m.ContextLength
			}
			if m.MaxOutputTokens > 0 {
				outputMap[idLower] = m.MaxOutputTokens
			}
			if idx := strings.LastIndex(idLower, "/"); idx >= 0 {
				shortID := idLower[idx+1:]
				catalogMap[shortID] = m
				if m.ContextLength > 0 {
					if _, exists := contextMap[shortID]; !exists {
						contextMap[shortID] = m.ContextLength
					}
				}
				if m.MaxOutputTokens > 0 {
					if _, exists := outputMap[shortID]; !exists {
						outputMap[shortID] = m.MaxOutputTokens
					}
				}
			}
		}
		if verbose {
			log.Printf("[DEBUG] Indexed %d models from /v1/models catalog for capability, context and output-limit validation.", len(catalogModels))
		}
	}

	// 2. Discover active providers via /api/providers/test-batch
	log.Println("[INFO] Testing provider connections via POST /api/providers/test-batch...")
	providerResults, err := sc.Client.TestBatchProviders(ctx)
	if err != nil {
		return nil, fmt.Errorf("provider batch test failed: %w", err)
	}

	type activeProvider struct {
		Name          string
		ConnectionIDs []string
	}

	report.TotalProvidersChecked = len(providerResults)
	var (
		activeProviders      []activeProvider
		activeProviderIndex  = make(map[string]int)
		activeProviderNames  []string
		passedConnectionSets = make(map[string]map[string]bool)
		providersPassed      int
	)
	for _, res := range providerResults {
		if res.Valid && res.Error == nil {
			providersPassed++
			provKey := strings.ToLower(strings.TrimSpace(res.Provider))
			idx, exists := activeProviderIndex[provKey]
			if !exists {
				idx = len(activeProviders)
				activeProviderIndex[provKey] = idx
				activeProviders = append(activeProviders, activeProvider{Name: res.Provider})
				activeProviderNames = append(activeProviderNames, res.Provider)
				passedConnectionSets[provKey] = make(map[string]bool)
			}
			connID := strings.TrimSpace(res.ConnectionID)
			if connID != "" && !passedConnectionSets[provKey][connID] {
				passedConnectionSets[provKey][connID] = true
				activeProviders[idx].ConnectionIDs = append(activeProviders[idx].ConnectionIDs, connID)
			}
		} else {
			if verbose {
				errMsg := "unknown"
				if res.Error != nil {
					errMsg = *res.Error
				}
				log.Printf("[DEBUG] Skipping provider %q: valid=%t, error=%s", res.Provider, res.Valid, errMsg)
			}
		}
	}

	report.ProvidersPassed = providersPassed
	log.Printf("[INFO] %d of %d providers passed health check: %v", providersPassed, len(providerResults), activeProviderNames)

	// 3. Load existing combo state to preserve working models and allow incremental updates
	var (
		currentSteps     []ComboStep
		targetComboID    string
		existingStrategy string
		comboExists      bool
	)

	existingCombos, listErr := sc.Client.ListCombos(ctx)
	if listErr != nil {
		log.Printf("[WARN] Unable to list combos (%v); will create combo if needed.", listErr)
	} else {
		for _, ex := range existingCombos {
			if strings.EqualFold(ex.Name, comboName) || (comboName != "" && strings.EqualFold(ex.ID, comboName)) {
				comboExists = true
				targetComboID = ex.ID
				existingStrategy = strings.TrimSpace(ex.Strategy)
				if targetComboID == "" {
					targetComboID = ex.Name
				}
				currentSteps = append([]ComboStep{}, ex.Models...)
				log.Printf("[INFO] Found existing combo %q (id: %s) with %d initial models.", comboName, targetComboID, len(currentSteps))
				break
			}
		}
	}

	saveCombo := func() (string, error) {
		sortStepsByContext(currentSteps, contextMap)

		if dryRun {
			log.Printf("[INFO] [DRY RUN] Would update combo %q with %d models.", comboName, len(currentSteps))
			for i, step := range currentSteps {
				ctxLen := lookupContextLength(contextMap, step.ProviderID, step.Model)
				if ctxLen > 0 {
					log.Printf("   [%02d] %s (provider: %s, context: %d)", i+1, step.Model, step.ProviderID, ctxLen)
				} else {
					log.Printf("   [%02d] %s (provider: %s)", i+1, step.Model, step.ProviderID)
				}
			}
			return "dry-run", nil
		}

		if len(currentSteps) == 0 {
			log.Printf("[WARN] Combo %q has 0 models remaining. Skipping update to avoid creating/leaving an empty combo.", comboName)
			return "skipped", nil
		}

		combo := Combo{
			ID:          comboName,
			Name:        comboName,
			Strategy:    strategy,
			Description: "Free models with tool calling and reasoning capabilities validated by combobreak",
			Models:      currentSteps,
		}

		if comboExists && targetComboID != "" {
			combo.ID = targetComboID
			updateErr := sc.Client.UpdateCombo(ctx, targetComboID, combo)
			if updateErr == nil {
				existingStrategy = strings.TrimSpace(strategy)
				return "updated", nil
			}
			// If Update returned 404, maybe it was deleted upstream; fallback to create
			if strings.Contains(updateErr.Error(), "404") {
				if createErr := sc.Client.CreateCombo(ctx, combo); createErr == nil {
					comboExists = true
					existingStrategy = strings.TrimSpace(strategy)
					return "created", nil
				}
			}
			return "", fmt.Errorf("failed to update combo %q (id: %s): %w", comboName, targetComboID, updateErr)
		}

		// Combo doesn't exist yet, create it
		createErr := sc.Client.CreateCombo(ctx, combo)
		if createErr == nil {
			comboExists = true
			existingStrategy = strings.TrimSpace(strategy)
			targetComboID = combo.ID
			if targetComboID == "" {
				targetComboID = combo.Name
			}
			return "created", nil
		}

		// If Create returned conflict (already exists), update it
		if strings.Contains(createErr.Error(), "409") || strings.Contains(strings.ToLower(createErr.Error()), "already exists") {
			targetID := combo.ID
			if targetID == "" {
				targetID = combo.Name
			}
			if updateErr := sc.Client.UpdateCombo(ctx, targetID, combo); updateErr == nil {
				comboExists = true
				existingStrategy = strings.TrimSpace(strategy)
				targetComboID = targetID
				return "updated", nil
			}
		}

		return "", fmt.Errorf("failed to create combo %q: %w", comboName, createErr)
	}

	// Clean existing combo steps: deduplicate and prune models failing capability, min-context, or min-output checks
	if comboExists && len(currentSteps) > 0 {
		cleaned, deduped := deduplicateSteps(currentSteps)
		cleaned, pruned := pruneInvalidSteps(cleaned, catalogMap, contextMap, outputMap, sc.Filter, comboName)
		if deduped || pruned {
			currentSteps = cleaned
			log.Printf("[INFO] Cleaned existing combo %q (deduped=%t, pruned=%t, %d models left). Updating combo in OmniRoute...",
				comboName, deduped, pruned, len(currentSteps))
			act, saveErr := saveCombo()
			if saveErr != nil {
				log.Printf("[ERROR] Failed to update combo after cleaning existing models: %v", saveErr)
			} else {
				report.Action = act
			}
		}
	}

	// 4. Sequential processing of each active provider
	for _, activeProv := range activeProviders {
		provider := activeProv.Name
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		if len(activeProv.ConnectionIDs) > 0 {
			if dryRun {
				log.Printf("[INFO] [DRY RUN] [%s] Skipping remote model import for %d connection(s).", provider, len(activeProv.ConnectionIDs))
			} else {
				for _, connID := range activeProv.ConnectionIDs {
					if err := ctx.Err(); err != nil {
						return nil, err
					}
					log.Printf("[INFO] [%s] Importing remote models for connection %s via POST /api/providers/%s/sync-models?mode=import...", provider, connID, connID)
					importResp, importErr := sc.Client.ImportProviderModels(ctx, connID)
					if importErr != nil {
						log.Printf("[WARN] [%s] Remote model import failed for connection %s: %v. Continuing...", provider, connID, importErr)
					} else if importResp != nil {
						log.Printf("[INFO] [%s] Remote models imported (connection: %s, synced: %d, available: %d, imported: %d, updated: %d, added: %d).",
							provider, connID, importResp.SyncedModels, importResp.AvailableModelsCount, importResp.ImportedCount, importResp.UpdatedCount, len(importResp.AddedModelIDs))
					}
				}
			}
		}

		if err := ctx.Err(); err != nil {
			return nil, err
		}

		log.Printf("[INFO] [%s] Fetching synced available models...", provider)
		syncedModels, syncErr := sc.Client.SyncAvailableModels(ctx, provider)
		if syncErr != nil {
			log.Printf("[WARN] [%s] Synchronization failed: %v. Continuing...", provider, syncErr)
		}

		if err := ctx.Err(); err != nil {
			return nil, err
		}

		log.Printf("[INFO] [%s] Fetching provider models...", provider)
		providerModelsResp, err := sc.Client.GetProviderModels(ctx, provider)
		if err != nil {
			if len(syncedModels) == 0 {
				log.Printf("[ERROR] [%s] Failed to fetch provider models: %v. Skipping provider.", provider, err)
				continue
			}
			log.Printf("[WARN] [%s] Failed to fetch provider models (%v); proceeding with %d synced model(s).", provider, err, len(syncedModels))
			providerModelsResp = &ProviderModelsResponse{}
		}

		if len(syncedModels) > 0 {
			providerModelsResp.Models = append(providerModelsResp.Models, syncedModels...)
		}

		// Enrich catalog, context & output-limit maps with provider-level model metadata
		for _, m := range providerModelsResp.Models {
			idLower := strings.ToLower(strings.TrimSpace(m.ID))
			if idLower == "" {
				continue
			}
			provKey := strings.ToLower(provider) + "/" + stripProviderPrefix(provider, idLower)
			if m.ContextLength > 0 {
				contextMap[provKey] = m.ContextLength
				if _, exists := contextMap[idLower]; !exists {
					contextMap[idLower] = m.ContextLength
				}
			}
			if m.MaxOutputTokens > 0 {
				outputMap[provKey] = m.MaxOutputTokens
				if _, exists := outputMap[idLower]; !exists {
					outputMap[idLower] = m.MaxOutputTokens
				}
			}
			if m.Capabilities != nil {
				if existing, ok := catalogMap[provKey]; !ok || existing.Capabilities == nil {
					catalogMap[provKey] = m
				}
			}
		}

		// Re-check existing combo steps now that provider-level metadata is loaded
		if comboExists && len(currentSteps) > 0 {
			if pruned, removed := pruneInvalidSteps(currentSteps, catalogMap, contextMap, outputMap, sc.Filter, comboName); removed {
				currentSteps = pruned
				log.Printf("[INFO] [%s] Pruned invalid/low-context/low-output models from combo %q (%d models left). Updating combo in OmniRoute...", provider, comboName, len(currentSteps))
				act, saveErr := saveCombo()
				if saveErr != nil {
					log.Printf("[ERROR] Failed to update combo after pruning models: %v", saveErr)
				} else {
					report.Action = act
				}
			}
		}

		// Collect candidate model IDs from models array and modelCompatOverrides
		candidates := sc.extractCandidateModels(provider, providerModelsResp, catalogMap, comboName, verbose)
		if len(candidates) == 0 {
			if verbose {
				log.Printf("[DEBUG] [%s] No models qualified after capability filtering.", provider)
			}
			continue
		}

		var candidateIDs []string
		for _, c := range candidates {
			candidateIDs = append(candidateIDs, c.ID)
		}

		log.Printf("[INFO] [%s] Unhiding %d candidate model(s) for chat...", provider, len(candidateIDs))
		if unhideErr := sc.Client.UnhideProviderModels(ctx, provider, candidateIDs); unhideErr != nil {
			log.Printf("[WARN] [%s] Failed to unhide models: %v. Attempting tests anyway.", provider, unhideErr)
		}

		// Test candidate models using a bounded worker pool and update combo progressively
		workers := sc.Concurrency
		if workers < 1 {
			workers = 1
		}
		if workers > len(candidates) {
			workers = len(candidates)
		}

		jobs := make(chan ModelEntry, len(candidates))
		for _, candidate := range candidates {
			jobs <- candidate
		}
		close(jobs)

		var (
			wg      sync.WaitGroup
			stateMu sync.Mutex
		)

		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for candidate := range jobs {
					if ctx.Err() != nil {
						return
					}

					modelID := candidate.ID

					log.Printf("[INFO] [%s] Testing model %q via POST /api/models/test...", provider, modelID)
					testResp, testErr := sc.Client.TestModel(ctx, provider, modelID)
					if testErr != nil {
						log.Printf("[WARN] [%s] Model %q transport error: %v. Treating as failed.", provider, modelID, testErr)
						_ = sc.Client.HideProviderModel(ctx, provider, modelID)

						stateMu.Lock()
						report.TotalModelsTested++
						report.ModelsFailed = append(report.ModelsFailed, fmt.Sprintf("%s/%s", provider, modelID))
						if newSteps, removed := removeStep(currentSteps, provider, modelID); removed {
							currentSteps = newSteps
							log.Printf("[WARN] [%s] Removed failed model %q from combo %q (%d models left). Updating combo in OmniRoute...",
								provider, modelID, comboName, len(currentSteps))
							act, err := saveCombo()
							if err != nil {
								log.Printf("[ERROR] Failed to update combo after removing %q: %v", modelID, err)
							} else {
								report.Action = act
							}
						}
						stateMu.Unlock()
						continue
					}

					if testResp.Status == "ok" && sc.ProbeTokens > 0 {
						log.Printf("[INFO] [%s] Probing model %q with ~%d tokens via POST /v1/chat/completions...", provider, modelID, sc.ProbeTokens)
						probeResp, probeErr := sc.Client.ProbeModelChat(ctx, provider, modelID, sc.ProbeTokens)
						if probeErr != nil {
							testResp = &ModelTestResponse{
								Status: "error",
								Error:  fmt.Sprintf("chat probe transport error: %v", probeErr),
							}
						} else if probeResp.Status != "ok" {
							testResp = probeResp
						} else {
							log.Printf("[INFO] [%s] Model %q PASSED ~%d-token chat probe (latency: %dms)", provider, modelID, sc.ProbeTokens, probeResp.LatencyMs)
						}
					}

					if testResp.Status == "ok" {
						log.Printf("[INFO] [%s] Model %q PASSED (latency: %dms)", provider, modelID, testResp.LatencyMs)
						stateMu.Lock()
						report.TotalModelsTested++
						if idx, found := containsStep(currentSteps, provider, modelID); !found {
							// Discovered new model: append to combo and update immediately
							step := ComboStep{
								Model:      modelID,
								ProviderID: provider,
							}
							currentSteps = append(currentSteps, step)
							log.Printf("[INFO] [%s] Discovered new model %q. Added to combo %q (now %d models). Updating combo in OmniRoute...",
								provider, modelID, comboName, len(currentSteps))
							act, err := saveCombo()
							if err != nil {
								log.Printf("[ERROR] Failed to update combo after adding %q: %v", modelID, err)
							} else {
								report.Action = act
								log.Printf("[INFO] Combo %q successfully %s with %d models.", comboName, act, len(currentSteps))
							}
						} else {
							// Model was already present; backfill providerID if empty
							if currentSteps[idx].ProviderID == "" {
								currentSteps[idx].ProviderID = provider
							}
							log.Printf("[INFO] [%s] Model %q PASSED and is already active in combo %q (%d models).",
								provider, modelID, comboName, len(currentSteps))
						}
						stateMu.Unlock()
					} else {
						log.Printf("[WARN] [%s] Model %q FAILED test (status: %s, code: %d, err: %s). Hiding in OmniRoute...",
							provider, modelID, testResp.Status, testResp.StatusCode, testResp.Error)
						if hideErr := sc.Client.HideProviderModel(ctx, provider, modelID); hideErr != nil {
							log.Printf("[WARN] [%s] Failed to hide model %q: %v", provider, modelID, hideErr)
						}

						stateMu.Lock()
						report.TotalModelsTested++
						report.ModelsFailed = append(report.ModelsFailed, fmt.Sprintf("%s/%s", provider, modelID))
						if newSteps, removed := removeStep(currentSteps, provider, modelID); removed {
							currentSteps = newSteps
							log.Printf("[WARN] [%s] Removed failed model %q from combo %q (%d models left). Updating combo in OmniRoute...",
								provider, modelID, comboName, len(currentSteps))
							act, err := saveCombo()
							if err != nil {
								log.Printf("[ERROR] Failed to update combo after removing %q: %v", modelID, err)
							} else {
								report.Action = act
							}
						}
						stateMu.Unlock()
					}
				}
			}()
		}

		wg.Wait()
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}

	reordered := sortStepsByContext(currentSteps, contextMap)
	strategyChanged := comboExists && strategy != "" && !strings.EqualFold(existingStrategy, strings.TrimSpace(strategy))
	if !dryRun && (reordered || strategyChanged) && comboExists && len(currentSteps) > 0 {
		if strategyChanged {
			log.Printf("[INFO] Strategy changed for combo %q (%q -> %q). Updating combo in OmniRoute...", comboName, existingStrategy, strategy)
		} else {
			log.Printf("[INFO] Reordered combo %q models by context length (largest first). Updating combo in OmniRoute...", comboName)
		}
		act, saveErr := saveCombo()
		if saveErr != nil {
			log.Printf("[ERROR] Failed to update combo after finalizing changes: %v", saveErr)
		} else {
			report.Action = act
		}
	}

	report.ModelsApproved = currentSteps
	log.Printf("[INFO] Validation finished: %d tested, %d approved in combo, %d failed.",
		report.TotalModelsTested, len(report.ModelsApproved), len(report.ModelsFailed))

	if dryRun {
		report.Action = "dry-run"
		return report, nil
	}

	if len(currentSteps) == 0 && report.Action == "none" {
		log.Println("[WARN] No models passed live validation. Skipping combo modification to prevent service interruption.")
		report.Action = "skipped"
		return report, nil
	}

	if report.Action == "none" && len(currentSteps) > 0 {
		report.Action = "preserved"
	}

	return report, nil
}

// stripProviderPrefix removes a leading "<provider>/" prefix from model (case-insensitive) if present.
func stripProviderPrefix(provider, model string) string {
	m := strings.TrimSpace(model)
	p := strings.TrimSpace(provider)
	if p == "" || m == "" {
		return m
	}
	prefix := strings.ToLower(p) + "/"
	if strings.HasPrefix(strings.ToLower(m), prefix) {
		return m[len(prefix):]
	}
	return m
}

// modelsMatch compares two model IDs belonging to the same provider, tolerating an optional "<provider>/" prefix.
func modelsMatch(provider, modelA, modelB string) bool {
	if strings.EqualFold(modelA, modelB) {
		return true
	}
	return strings.EqualFold(stripProviderPrefix(provider, modelA), stripProviderPrefix(provider, modelB))
}

// containsStep checks whether a model step already exists in the given slice
func containsStep(steps []ComboStep, provider, model string) (int, bool) {
	for i, s := range steps {
		if strings.EqualFold(s.ProviderID, provider) && modelsMatch(provider, s.Model, model) {
			return i, true
		}
	}
	for i, s := range steps {
		if s.ProviderID == "" && modelsMatch(provider, s.Model, model) {
			return i, true
		}
	}
	return -1, false
}

// removeStep removes all occurrences matching provider and model from steps
func removeStep(steps []ComboStep, provider, model string) ([]ComboStep, bool) {
	var remaining []ComboStep
	removed := false
	for _, s := range steps {
		providerMatches := s.ProviderID == "" || strings.EqualFold(s.ProviderID, provider)
		if providerMatches && modelsMatch(provider, s.Model, model) {
			removed = true
		} else {
			remaining = append(remaining, s)
		}
	}
	return remaining, removed
}

// deduplicateSteps removes duplicate (provider, model) entries while preserving order.
func deduplicateSteps(steps []ComboStep) ([]ComboStep, bool) {
	if len(steps) < 2 {
		return steps, false
	}

	seen := make(map[string]bool, len(steps))
	var unique []ComboStep
	removed := false

	for _, s := range steps {
		provLower := strings.ToLower(strings.TrimSpace(s.ProviderID))
		bareLower := strings.ToLower(stripProviderPrefix(s.ProviderID, s.Model))
		key := provLower + "|" + bareLower
		if seen[key] {
			removed = true
			continue
		}
		seen[key] = true
		unique = append(unique, s)
	}
	return unique, removed
}

// lookupCatalogEntry resolves the catalog metadata for a provider/model pair
func lookupCatalogEntry(catalog map[string]ModelEntry, provider, modelID string) (ModelEntry, bool) {
	if len(catalog) == 0 {
		return ModelEntry{}, false
	}
	idLower := strings.ToLower(strings.TrimSpace(modelID))
	if idLower == "" {
		return ModelEntry{}, false
	}
	bareLower := strings.ToLower(stripProviderPrefix(provider, modelID))
	if provider != "" {
		provLower := strings.ToLower(provider)
		// Check exact provider/idLower first (handles double-prefixed catalog IDs like openrouter/openrouter/free)
		if entry, ok := catalog[provLower+"/"+idLower]; ok {
			return entry, true
		}
		if entry, ok := catalog[provLower+"/"+bareLower]; ok {
			return entry, true
		}
	}
	if entry, ok := catalog[idLower]; ok {
		return entry, true
	}
	if bareLower != idLower {
		if entry, ok := catalog[bareLower]; ok {
			return entry, true
		}
	}
	if idx := strings.LastIndex(bareLower, "/"); idx >= 0 {
		if entry, ok := catalog[bareLower[idx+1:]]; ok {
			return entry, true
		}
	}
	return ModelEntry{}, false
}

// lookupTokenLimit resolves a numeric token limit (context length or max output tokens) for a provider/model pair
func lookupTokenLimit(limitMap map[string]int64, provider, modelID string) int64 {
	if len(limitMap) == 0 {
		return 0
	}
	idLower := strings.ToLower(strings.TrimSpace(modelID))
	if idLower == "" {
		return 0
	}
	bareLower := strings.ToLower(stripProviderPrefix(provider, modelID))
	if provider != "" {
		provLower := strings.ToLower(provider)
		if v, ok := limitMap[provLower+"/"+idLower]; ok && v > 0 {
			return v
		}
		if v, ok := limitMap[provLower+"/"+bareLower]; ok && v > 0 {
			return v
		}
	}
	if v, ok := limitMap[idLower]; ok && v > 0 {
		return v
	}
	if bareLower != idLower {
		if v, ok := limitMap[bareLower]; ok && v > 0 {
			return v
		}
	}
	if idx := strings.LastIndex(bareLower, "/"); idx >= 0 {
		if v, ok := limitMap[bareLower[idx+1:]]; ok && v > 0 {
			return v
		}
	}
	return 0
}

// lookupContextLength resolves the known context window for a provider/model pair
func lookupContextLength(contextMap map[string]int64, provider, modelID string) int64 {
	return lookupTokenLimit(contextMap, provider, modelID)
}

// lookupMaxOutputTokens resolves the known max output token limit for a provider/model pair
func lookupMaxOutputTokens(outputMap map[string]int64, provider, modelID string) int64 {
	return lookupTokenLimit(outputMap, provider, modelID)
}

// sortStepsByContext orders combo steps from largest to smallest known context window.
// Models without context metadata (0) are placed after models with known context.
// Returns true if the slice order changed.
func sortStepsByContext(steps []ComboStep, contextMap map[string]int64) bool {
	if len(steps) < 2 {
		return false
	}

	before := make([]string, len(steps))
	for i, s := range steps {
		before[i] = s.ProviderID + "/" + s.Model
	}

	sort.SliceStable(steps, func(i, j int) bool {
		ctxI := lookupContextLength(contextMap, steps[i].ProviderID, steps[i].Model)
		ctxJ := lookupContextLength(contextMap, steps[j].ProviderID, steps[j].Model)
		return ctxI > ctxJ
	})

	for i, s := range steps {
		if before[i] != s.ProviderID+"/"+s.Model {
			return true
		}
	}
	return false
}

// pruneInvalidSteps removes steps that fail the minimum context/output thresholds or required capabilities (tool calling + reasoning).
func pruneInvalidSteps(
	steps []ComboStep,
	catalog map[string]ModelEntry,
	contextMap map[string]int64,
	outputMap map[string]int64,
	filter *ModelFilter,
	comboName string,
) ([]ComboStep, bool) {
	if len(steps) == 0 || filter == nil {
		return steps, false
	}

	var kept []ComboStep
	removed := false
	for _, s := range steps {
		ctxLen := lookupContextLength(contextMap, s.ProviderID, s.Model)
		if filter.MinContextLength > 0 && ctxLen > 0 && ctxLen < filter.MinContextLength {
			log.Printf("[WARN] Removing existing model %q (provider: %s) from combo %q: context_length=%d < min=%d",
				s.Model, s.ProviderID, comboName, ctxLen, filter.MinContextLength)
			removed = true
			continue
		}

		maxOut := lookupMaxOutputTokens(outputMap, s.ProviderID, s.Model)
		if filter.MinOutputTokens > 0 && maxOut > 0 && maxOut < filter.MinOutputTokens {
			log.Printf("[WARN] Removing existing model %q (provider: %s) from combo %q: max_output_tokens=%d < min=%d",
				s.Model, s.ProviderID, comboName, maxOut, filter.MinOutputTokens)
			removed = true
			continue
		}

		if catEntry, found := lookupCatalogEntry(catalog, s.ProviderID, s.Model); found && catEntry.Capabilities != nil {
			hasTools := filter.HasToolCalling(&catEntry)
			hasReason := filter.HasReasoning(&catEntry)
			if !hasTools || (filter.RequireReasoning && !hasReason) {
				log.Printf("[WARN] Removing existing model %q (provider: %s) from combo %q: missing required capabilities (tools=%t, reasoning=%t)",
					s.Model, s.ProviderID, comboName, hasTools, hasReason)
				removed = true
				continue
			}
		}

		kept = append(kept, s)
	}
	return kept, removed
}

// extractCandidateModels collects models from provider response and filters by tool calling, reasoning, min context, and min output tokens
func (sc *SyncCoordinator) extractCandidateModels(
	provider string,
	resp *ProviderModelsResponse,
	catalog map[string]ModelEntry,
	comboName string,
	verbose bool,
) []ModelEntry {
	seen := make(map[string]bool)
	var candidates []ModelEntry

	comboLower := strings.ToLower(comboName)

	addCandidate := func(id string, entry *ModelEntry) {
		idTrimmed := strings.TrimSpace(id)
		if idTrimmed == "" || seen[idTrimmed] {
			return
		}
		seen[idTrimmed] = true

		idLower := strings.ToLower(idTrimmed)
		// Exclude combo itself to prevent recursive routing loops
		if idLower == comboLower || strings.HasSuffix(idLower, "/"+comboLower) {
			return
		}

		// Resolve capabilities, context length, and max output tokens from entry or catalog
		var caps *ModelCapabilities
		var ctxLen int64
		var maxOut int64

		if entry != nil {
			if entry.Capabilities != nil {
				caps = entry.Capabilities
			}
			if entry.ContextLength > 0 {
				ctxLen = entry.ContextLength
			}
			if entry.MaxOutputTokens > 0 {
				maxOut = entry.MaxOutputTokens
			}
		}

		mergeCatalog := func(catEntry ModelEntry) {
			if caps == nil && catEntry.Capabilities != nil {
				caps = catEntry.Capabilities
			}
			if ctxLen <= 0 && catEntry.ContextLength > 0 {
				ctxLen = catEntry.ContextLength
			}
			if maxOut <= 0 && catEntry.MaxOutputTokens > 0 {
				maxOut = catEntry.MaxOutputTokens
			}
		}

		if catEntry, found := catalog[strings.ToLower(provider+"/"+idTrimmed)]; found {
			mergeCatalog(catEntry)
		}
		if catEntry, found := catalog[idLower]; found {
			mergeCatalog(catEntry)
		}
		if idx := strings.LastIndex(idLower, "/"); idx >= 0 {
			if catEntry, found := catalog[idLower[idx+1:]]; found {
				mergeCatalog(catEntry)
			}
		}

		m := ModelEntry{
			ID:              idTrimmed,
			Capabilities:    caps,
			ContextLength:   ctxLen,
			MaxOutputTokens: maxOut,
		}

		// Verify tool calling (and reasoning when required) capabilities when available
		if caps != nil && sc.Filter != nil {
			hasTools := sc.Filter.HasToolCalling(&m)
			hasReason := sc.Filter.HasReasoning(&m)
			if !hasTools || (sc.Filter.RequireReasoning && !hasReason) {
				if verbose {
					log.Printf("[DEBUG] [%s] Excluding %q: tools=%t, reasoning=%t", provider, idTrimmed, hasTools, hasReason)
				}
				return
			}
		}

		// Verify minimum context window when context metadata is available
		if sc.Filter != nil && !sc.Filter.MeetsMinContext(&m) {
			if verbose {
				log.Printf("[DEBUG] [%s] Excluding %q: context_length=%d < min=%d", provider, idTrimmed, m.ContextLength, sc.Filter.MinContextLength)
			}
			return
		}

		// Verify minimum max output tokens when output metadata is available
		if sc.Filter != nil && !sc.Filter.MeetsMinOutput(&m) {
			if verbose {
				log.Printf("[DEBUG] [%s] Excluding %q: max_output_tokens=%d < min=%d", provider, idTrimmed, m.MaxOutputTokens, sc.Filter.MinOutputTokens)
			}
			return
		}

		candidates = append(candidates, m)
	}

	// 1. From models slice
	for _, m := range resp.Models {
		entry := m
		addCandidate(m.ID, &entry)
	}

	// 2. From modelCompatOverrides
	for _, ov := range resp.ModelCompatOverrides {
		addCandidate(ov.ID, nil)
	}

	// 3. From hiddenModelsByProvider
	if hiddenList, ok := resp.HiddenModelsByProvider[provider]; ok {
		for _, hid := range hiddenList {
			addCandidate(hid, nil)
		}
	}

	return candidates
}
