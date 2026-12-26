package config

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// DefaultMinContextLength is the default minimum context window (128k tokens)
const DefaultMinContextLength int64 = 128000

// DefaultMinOutputTokens is the default minimum max output tokens (16k tokens)
const DefaultMinOutputTokens int64 = 16384

// DefaultProbeTokens is the default approximate input token size for the chat completion validation probe
const DefaultProbeTokens int = 8192

// DefaultTestConcurrency is the default number of parallel workers used to test models
const DefaultTestConcurrency int = 4

// DefaultRequireReasoning controls whether models must declare reasoning capability by default
const DefaultRequireReasoning bool = false

// DefaultStrategy is the default OmniRoute combo routing strategy
const DefaultStrategy string = "least-used"

// Config holds the runtime configuration for combobreak
type Config struct {
	BaseURL          string
	APIKey           string
	ComboName        string
	Strategy         string
	DryRun           bool
	Verbose          bool
	Interval         time.Duration
	Timeout          time.Duration
	MinContextLength int64
	MinOutputTokens  int64
	ProbeTokens      int
	TestConcurrency  int
	RequireReasoning bool
}

// LoadFromEnvAndFlags loads configurations prioritizing flags, then environment variables, with fallback defaults
func LoadFromEnvAndFlags(args []string) (*Config, error) {
	// Try loading .env if present
	_ = loadDotEnv(".env")

	defaultTimeout := 60 * time.Second
	if envTimeout := os.Getenv("OMNIROUTE_TIMEOUT"); envTimeout != "" {
		if d, err := time.ParseDuration(envTimeout); err == nil {
			defaultTimeout = d
		} else {
			return nil, fmt.Errorf("invalid OMNIROUTE_TIMEOUT: %w", err)
		}
	}

	defaultMinContext := DefaultMinContextLength
	if envMinCtx := os.Getenv("MIN_CONTEXT_LENGTH"); envMinCtx != "" {
		parsed, err := strconv.ParseInt(strings.TrimSpace(envMinCtx), 10, 64)
		if err != nil || parsed < 0 {
			return nil, fmt.Errorf("invalid MIN_CONTEXT_LENGTH %q: must be a non-negative integer", envMinCtx)
		}
		defaultMinContext = parsed
	}

	defaultMinOutput := DefaultMinOutputTokens
	if envMinOut := os.Getenv("MIN_OUTPUT_TOKENS"); envMinOut != "" {
		parsed, err := strconv.ParseInt(strings.TrimSpace(envMinOut), 10, 64)
		if err != nil || parsed < 0 {
			return nil, fmt.Errorf("invalid MIN_OUTPUT_TOKENS %q: must be a non-negative integer", envMinOut)
		}
		defaultMinOutput = parsed
	}

	defaultProbeTokens := DefaultProbeTokens
	if envProbe := os.Getenv("TEST_PROBE_TOKENS"); envProbe != "" {
		parsed, err := strconv.Atoi(strings.TrimSpace(envProbe))
		if err != nil || parsed < 0 {
			return nil, fmt.Errorf("invalid TEST_PROBE_TOKENS %q: must be a non-negative integer", envProbe)
		}
		defaultProbeTokens = parsed
	}

	defaultConcurrency := DefaultTestConcurrency
	if envConc := os.Getenv("TEST_CONCURRENCY"); envConc != "" {
		parsed, err := strconv.Atoi(strings.TrimSpace(envConc))
		if err != nil || parsed < 1 {
			return nil, fmt.Errorf("invalid TEST_CONCURRENCY %q: must be a positive integer", envConc)
		}
		defaultConcurrency = parsed
	}

	defaultRequireReasoning := DefaultRequireReasoning
	if envReqReason := os.Getenv("REQUIRE_REASONING"); envReqReason != "" {
		parsed, err := strconv.ParseBool(strings.TrimSpace(envReqReason))
		if err != nil {
			return nil, fmt.Errorf("invalid REQUIRE_REASONING %q: must be a boolean", envReqReason)
		}
		defaultRequireReasoning = parsed
	}

	cfg := &Config{
		BaseURL:          getEnvOrDefault("OMNIROUTE_BASE_URL", "http://localhost:20128"),
		APIKey:           os.Getenv("OMNIROUTE_API_KEY"),
		ComboName:        getEnvOrDefault("COMBO_NAME", "combobreak"),
		Strategy:         getEnvOrDefault("COMBO_STRATEGY", DefaultStrategy),
		Timeout:          defaultTimeout,
		MinContextLength: defaultMinContext,
		MinOutputTokens:  defaultMinOutput,
		ProbeTokens:      defaultProbeTokens,
		TestConcurrency:  defaultConcurrency,
		RequireReasoning: defaultRequireReasoning,
	}

	fs := flag.NewFlagSet("combobreak", flag.ContinueOnError)
	fs.StringVar(&cfg.BaseURL, "base-url", cfg.BaseURL, "OmniRoute base URL (env: OMNIROUTE_BASE_URL)")
	fs.StringVar(&cfg.APIKey, "api-key", cfg.APIKey, "OmniRoute API Key (env: OMNIROUTE_API_KEY)")
	fs.StringVar(&cfg.ComboName, "combo-name", cfg.ComboName, "Name of the combo to create or update")
	fs.StringVar(&cfg.Strategy, "strategy", cfg.Strategy, "Combo routing strategy (least-used, auto, round-robin, priority, context-optimized, etc.; env: COMBO_STRATEGY)")
	fs.BoolVar(&cfg.DryRun, "dry-run", false, "Preview matching models without modifying combos in OmniRoute")
	fs.BoolVar(&cfg.Verbose, "verbose", false, "Enable verbose logging of model evaluations")
	fs.DurationVar(&cfg.Interval, "interval", 0, "Periodic sync interval (e.g. 1h, 30m). If 0, runs once and exits")
	fs.DurationVar(&cfg.Timeout, "timeout", cfg.Timeout, "HTTP client timeout (env: OMNIROUTE_TIMEOUT)")
	fs.Int64Var(&cfg.MinContextLength, "min-context", cfg.MinContextLength, "Minimum context window in tokens (0 to disable; env: MIN_CONTEXT_LENGTH)")
	fs.Int64Var(&cfg.MinOutputTokens, "min-output-tokens", cfg.MinOutputTokens, "Minimum max output tokens (0 to disable; env: MIN_OUTPUT_TOKENS)")
	fs.IntVar(&cfg.ProbeTokens, "probe-tokens", cfg.ProbeTokens, "Approximate input tokens for /v1/chat/completions balance/context probe (0 to disable; env: TEST_PROBE_TOKENS)")
	fs.IntVar(&cfg.TestConcurrency, "concurrency", cfg.TestConcurrency, "Number of parallel workers for model testing (env: TEST_CONCURRENCY)")
	fs.BoolVar(&cfg.RequireReasoning, "require-reasoning", cfg.RequireReasoning, "Require reasoning capability on models (env: REQUIRE_REASONING)")

	if err := fs.Parse(args); err != nil {
		return nil, err
	}

	if cfg.MinContextLength < 0 {
		return nil, fmt.Errorf("min-context must be non-negative, got %d", cfg.MinContextLength)
	}
	if cfg.MinOutputTokens < 0 {
		return nil, fmt.Errorf("min-output-tokens must be non-negative, got %d", cfg.MinOutputTokens)
	}
	if cfg.ProbeTokens < 0 {
		return nil, fmt.Errorf("probe-tokens must be non-negative, got %d", cfg.ProbeTokens)
	}
	if cfg.TestConcurrency < 1 {
		return nil, fmt.Errorf("concurrency must be at least 1, got %d", cfg.TestConcurrency)
	}

	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	if cfg.BaseURL == "" {
		return nil, fmt.Errorf("OMNIROUTE_BASE_URL is required")
	}

	if cfg.ComboName == "" {
		cfg.ComboName = "combobreak"
	}
	if cfg.Strategy == "" {
		cfg.Strategy = DefaultStrategy
	}

	return cfg, nil
}

func getEnvOrDefault(key, fallback string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return fallback
}

// loadDotEnv loads simple KEY=VALUE pairs from a .env file if it exists
func loadDotEnv(filepath string) error {
	file, err := os.Open(filepath)
	if err != nil {
		return err
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) == 2 {
			k := strings.TrimSpace(parts[0])
			v := strings.TrimSpace(parts[1])
			v = strings.Trim(v, `"'`)
			// Only set if not already set in environment
			if os.Getenv(k) == "" {
				_ = os.Setenv(k, v)
			}
		}
	}
	return scanner.Err()
}
