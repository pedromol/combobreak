package config

import (
	"os"
	"testing"
	"time"
)

func TestLoadFromEnvAndFlags(t *testing.T) {
	_ = os.Setenv("OMNIROUTE_BASE_URL", "http://127.0.0.1:8080/")
	_ = os.Setenv("OMNIROUTE_API_KEY", "env-api-key")
	defer func() {
		_ = os.Unsetenv("OMNIROUTE_BASE_URL")
		_ = os.Unsetenv("OMNIROUTE_API_KEY")
	}()

	cfg, err := LoadFromEnvAndFlags([]string{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if cfg.BaseURL != "http://127.0.0.1:8080" {
		t.Errorf("expected trimmed base url http://127.0.0.1:8080, got %s", cfg.BaseURL)
	}
	if cfg.APIKey != "env-api-key" {
		t.Errorf("expected API key env-api-key, got %s", cfg.APIKey)
	}
	if cfg.ComboName != "combobreak" {
		t.Errorf("expected default combo name combobreak, got %s", cfg.ComboName)
	}
	if cfg.Strategy != DefaultStrategy {
		t.Errorf("expected default strategy %s, got %s", DefaultStrategy, cfg.Strategy)
	}
	if cfg.Timeout != 60*time.Second {
		t.Errorf("expected default timeout 60s, got %v", cfg.Timeout)
	}
	if cfg.MinContextLength != DefaultMinContextLength {
		t.Errorf("expected default min context %d, got %d", DefaultMinContextLength, cfg.MinContextLength)
	}
	if cfg.MinOutputTokens != DefaultMinOutputTokens {
		t.Errorf("expected default min output %d, got %d", DefaultMinOutputTokens, cfg.MinOutputTokens)
	}
	if cfg.ProbeTokens != DefaultProbeTokens {
		t.Errorf("expected default probe tokens %d, got %d", DefaultProbeTokens, cfg.ProbeTokens)
	}
	if cfg.TestConcurrency != DefaultTestConcurrency {
		t.Errorf("expected default concurrency %d, got %d", DefaultTestConcurrency, cfg.TestConcurrency)
	}
	if cfg.RequireReasoning != DefaultRequireReasoning {
		t.Errorf("expected default RequireReasoning %t, got %t", DefaultRequireReasoning, cfg.RequireReasoning)
	}
}

func TestLoadFromEnvAndFlags_RequireReasoning(t *testing.T) {
	_ = os.Setenv("REQUIRE_REASONING", "true")
	defer func() {
		_ = os.Unsetenv("REQUIRE_REASONING")
	}()

	cfg, err := LoadFromEnvAndFlags([]string{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !cfg.RequireReasoning {
		t.Errorf("expected RequireReasoning=true from env")
	}

	cfgFlag, err := LoadFromEnvAndFlags([]string{"-require-reasoning=false"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfgFlag.RequireReasoning {
		t.Errorf("expected RequireReasoning=false from flag override")
	}

	_ = os.Setenv("REQUIRE_REASONING", "maybe")
	if _, err := LoadFromEnvAndFlags([]string{}); err == nil {
		t.Fatal("expected error for invalid REQUIRE_REASONING, got nil")
	}
}

func TestLoadFromEnvAndFlags_Concurrency(t *testing.T) {
	_ = os.Setenv("TEST_CONCURRENCY", "8")
	defer func() {
		_ = os.Unsetenv("TEST_CONCURRENCY")
	}()

	cfg, err := LoadFromEnvAndFlags([]string{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.TestConcurrency != 8 {
		t.Errorf("expected TestConcurrency 8 from env, got %d", cfg.TestConcurrency)
	}

	cfgFlag, err := LoadFromEnvAndFlags([]string{"-concurrency", "2"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfgFlag.TestConcurrency != 2 {
		t.Errorf("expected TestConcurrency 2 from flag override, got %d", cfgFlag.TestConcurrency)
	}

	_ = os.Setenv("TEST_CONCURRENCY", "0")
	if _, err := LoadFromEnvAndFlags([]string{}); err == nil {
		t.Fatal("expected error for TEST_CONCURRENCY=0, got nil")
	}
	_ = os.Unsetenv("TEST_CONCURRENCY")
	if _, err := LoadFromEnvAndFlags([]string{"-concurrency", "0"}); err == nil {
		t.Fatal("expected error for -concurrency=0, got nil")
	}
}

func TestLoadFromEnvAndFlags_ProbeTokens(t *testing.T) {
	_ = os.Setenv("TEST_PROBE_TOKENS", "4096")
	defer func() {
		_ = os.Unsetenv("TEST_PROBE_TOKENS")
	}()

	cfg, err := LoadFromEnvAndFlags([]string{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.ProbeTokens != 4096 {
		t.Errorf("expected ProbeTokens 4096 from env, got %d", cfg.ProbeTokens)
	}

	cfgFlag, err := LoadFromEnvAndFlags([]string{"-probe-tokens", "0"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfgFlag.ProbeTokens != 0 {
		t.Errorf("expected ProbeTokens 0 from flag override, got %d", cfgFlag.ProbeTokens)
	}

	_ = os.Setenv("TEST_PROBE_TOKENS", "-5")
	if _, err := LoadFromEnvAndFlags([]string{}); err == nil {
		t.Fatal("expected error for negative TEST_PROBE_TOKENS, got nil")
	}
	_ = os.Unsetenv("TEST_PROBE_TOKENS")
	if _, err := LoadFromEnvAndFlags([]string{"-probe-tokens", "-1"}); err == nil {
		t.Fatal("expected error for negative -probe-tokens flag, got nil")
	}
}

func TestLoadFromEnvAndFlags_MinContext(t *testing.T) {
	_ = os.Setenv("MIN_CONTEXT_LENGTH", "65536")
	defer func() {
		_ = os.Unsetenv("MIN_CONTEXT_LENGTH")
	}()

	cfg, err := LoadFromEnvAndFlags([]string{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.MinContextLength != 65536 {
		t.Errorf("expected MinContextLength 65536 from env, got %d", cfg.MinContextLength)
	}

	// Flag overrides env (including 0 to disable)
	cfgFlag, err := LoadFromEnvAndFlags([]string{"-min-context", "0"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfgFlag.MinContextLength != 0 {
		t.Errorf("expected MinContextLength 0 from flag override, got %d", cfgFlag.MinContextLength)
	}
}

func TestLoadFromEnvAndFlags_InvalidMinContext(t *testing.T) {
	_ = os.Setenv("MIN_CONTEXT_LENGTH", "not-a-number")
	defer func() {
		_ = os.Unsetenv("MIN_CONTEXT_LENGTH")
	}()

	if _, err := LoadFromEnvAndFlags([]string{}); err == nil {
		t.Fatal("expected error for invalid MIN_CONTEXT_LENGTH, got nil")
	}

	_ = os.Setenv("MIN_CONTEXT_LENGTH", "-100")
	if _, err := LoadFromEnvAndFlags([]string{}); err == nil {
		t.Fatal("expected error for negative MIN_CONTEXT_LENGTH, got nil")
	}

	_ = os.Unsetenv("MIN_CONTEXT_LENGTH")
	if _, err := LoadFromEnvAndFlags([]string{"-min-context", "-1"}); err == nil {
		t.Fatal("expected error for negative -min-context flag, got nil")
	}
}

func TestLoadFromEnvAndFlags_MinOutputTokens(t *testing.T) {
	_ = os.Setenv("MIN_OUTPUT_TOKENS", "32768")
	defer func() {
		_ = os.Unsetenv("MIN_OUTPUT_TOKENS")
	}()

	cfg, err := LoadFromEnvAndFlags([]string{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.MinOutputTokens != 32768 {
		t.Errorf("expected MinOutputTokens 32768 from env, got %d", cfg.MinOutputTokens)
	}

	// Flag overrides env (including 0 to disable)
	cfgFlag, err := LoadFromEnvAndFlags([]string{"-min-output-tokens", "0"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfgFlag.MinOutputTokens != 0 {
		t.Errorf("expected MinOutputTokens 0 from flag override, got %d", cfgFlag.MinOutputTokens)
	}

	_ = os.Setenv("MIN_OUTPUT_TOKENS", "invalid")
	if _, err := LoadFromEnvAndFlags([]string{}); err == nil {
		t.Fatal("expected error for invalid MIN_OUTPUT_TOKENS, got nil")
	}

	_ = os.Setenv("MIN_OUTPUT_TOKENS", "-10")
	if _, err := LoadFromEnvAndFlags([]string{}); err == nil {
		t.Fatal("expected error for negative MIN_OUTPUT_TOKENS, got nil")
	}

	_ = os.Unsetenv("MIN_OUTPUT_TOKENS")
	if _, err := LoadFromEnvAndFlags([]string{"-min-output-tokens", "-1"}); err == nil {
		t.Fatal("expected error for negative -min-output-tokens flag, got nil")
	}
}

func TestLoadFromEnvAndFlags_EnvTimeout(t *testing.T) {
	_ = os.Setenv("OMNIROUTE_TIMEOUT", "45s")
	defer func() {
		_ = os.Unsetenv("OMNIROUTE_TIMEOUT")
	}()

	cfg, err := LoadFromEnvAndFlags([]string{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if cfg.Timeout != 45*time.Second {
		t.Errorf("expected timeout 45s from env, got %v", cfg.Timeout)
	}
}

func TestLoadFromEnvAndFlags_InvalidEnvTimeout(t *testing.T) {
	_ = os.Setenv("OMNIROUTE_TIMEOUT", "invalid-duration")
	defer func() {
		_ = os.Unsetenv("OMNIROUTE_TIMEOUT")
	}()

	_, err := LoadFromEnvAndFlags([]string{})
	if err == nil {
		t.Fatal("expected error for invalid OMNIROUTE_TIMEOUT, got nil")
	}
}

func TestLoadFromEnvAndFlags_FlagOverride(t *testing.T) {
	args := []string{
		"-base-url", "https://api.omniroute.local",
		"-api-key", "flag-key",
		"-combo-name", "custom-combo",
		"-dry-run",
		"-verbose",
		"-interval", "15m",
		"-timeout", "10s",
	}

	cfg, err := LoadFromEnvAndFlags(args)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if cfg.BaseURL != "https://api.omniroute.local" {
		t.Errorf("expected base URL override, got %s", cfg.BaseURL)
	}
	if cfg.APIKey != "flag-key" {
		t.Errorf("expected API key override, got %s", cfg.APIKey)
	}
	if cfg.ComboName != "custom-combo" {
		t.Errorf("expected combo name override, got %s", cfg.ComboName)
	}
	if !cfg.DryRun {
		t.Errorf("expected DryRun=true")
	}
	if !cfg.Verbose {
		t.Errorf("expected Verbose=true")
	}
	if cfg.Interval != 15*time.Minute {
		t.Errorf("expected Interval 15m, got %v", cfg.Interval)
	}
	if cfg.Timeout != 10*time.Second {
		t.Errorf("expected Timeout 10s, got %v", cfg.Timeout)
	}
}

func TestLoadFromEnvAndFlags_Strategy(t *testing.T) {
	_ = os.Setenv("COMBO_STRATEGY", "auto")
	defer func() {
		_ = os.Unsetenv("COMBO_STRATEGY")
	}()

	cfg, err := LoadFromEnvAndFlags([]string{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Strategy != "auto" {
		t.Errorf("expected Strategy auto from env, got %s", cfg.Strategy)
	}

	cfgFlag, err := LoadFromEnvAndFlags([]string{"-strategy", "round-robin"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfgFlag.Strategy != "round-robin" {
		t.Errorf("expected Strategy round-robin from flag override, got %s", cfgFlag.Strategy)
	}

	cfgEmpty, err := LoadFromEnvAndFlags([]string{"-strategy", ""})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfgEmpty.Strategy != DefaultStrategy {
		t.Errorf("expected empty Strategy flag to fallback to %s, got %s", DefaultStrategy, cfgEmpty.Strategy)
	}
}
