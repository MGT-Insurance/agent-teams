package cost

import (
	"math"
	"testing"
)

func TestCost_knownModels(t *testing.T) {
	tests := []struct {
		name    string
		model   string
		usage   TokenUsage
		wantUSD float64
		wantOK  bool
	}{
		{
			name:    "opus exact match, all zeros",
			model:   "claude-opus-4-8",
			usage:   TokenUsage{},
			wantUSD: 0,
			wantOK:  true,
		},
		{
			name:  "opus input+output only",
			model: "claude-opus-4-8",
			usage: TokenUsage{InputTokens: 1_000_000, OutputTokens: 1_000_000},
			// 1M×$5 + 1M×$25 = $30
			wantUSD: 30.0,
			wantOK:  true,
		},
		{
			name:  "haiku with date-stamp suffix (prefix match)",
			model: "claude-haiku-4-5-20251001",
			usage: TokenUsage{InputTokens: 1_000_000},
			// 1M×$1 = $1
			wantUSD: 1.0,
			wantOK:  true,
		},
		{
			name:  "sonnet cache read",
			model: "claude-sonnet-4-6",
			usage: TokenUsage{CacheReadInputTokens: 1_000_000},
			// 1M×$0.30 = $0.30
			wantUSD: 0.30,
			wantOK:  true,
		},
		{
			name:  "sonnet-5 exact match",
			model: "claude-sonnet-5",
			usage: TokenUsage{InputTokens: 1_000_000, OutputTokens: 1_000_000},
			// 1M×$3 + 1M×$15 = $18
			wantUSD: 18.0,
			wantOK:  true,
		},
		{
			name:  "sonnet-5 with date-stamp suffix (prefix match)",
			model: "claude-sonnet-5-20260315",
			usage: TokenUsage{InputTokens: 1_000_000},
			// 1M×$3 = $3
			wantUSD: 3.0,
			wantOK:  true,
		},
		{
			name:  "fable output",
			model: "claude-fable-5",
			usage: TokenUsage{OutputTokens: 1_000_000},
			// 1M×$50 = $50
			wantUSD: 50.0,
			wantOK:  true,
		},
		{
			name:  "opus-5-5 input+output",
			model: "claude-opus-5-5",
			usage: TokenUsage{InputTokens: 1_000_000, OutputTokens: 1_000_000},
			// 1M×$4 + 1M×$20 = $24
			wantUSD: 24.0,
			wantOK:  true,
		},
		{
			name:  "opus-5-5 cache read and writes",
			model: "claude-opus-5-5",
			usage: TokenUsage{CacheReadInputTokens: 1_000_000, CacheCreation5mTokens: 1_000_000, CacheCreation1hTokens: 1_000_000},
			// 1M×$0.20 + 1M×$5 + 1M×$8 = $13.20
			wantUSD: 13.20,
			wantOK:  true,
		},
		{
			name:  "haiku-5-5 with date-stamp suffix (prefix match)",
			model: "claude-haiku-5-5-20261001",
			usage: TokenUsage{InputTokens: 1_000_000, OutputTokens: 1_000_000},
			// 1M×$0.10 + 1M×$0.50 = $0.60
			wantUSD: 0.60,
			wantOK:  true,
		},
		{
			name:  "opus-5-6 all five rates",
			model: "claude-opus-5-6",
			usage: TokenUsage{InputTokens: 1_000_000, OutputTokens: 1_000_000, CacheCreation5mTokens: 1_000_000, CacheCreation1hTokens: 1_000_000, CacheReadInputTokens: 1_000_000},
			// 1M each: $4 + $20 + $5 + $8 + $0.20 = $37.20
			wantUSD: 37.20,
			wantOK:  true,
		},
		{
			name:  "sonnet-5-6 all five rates",
			model: "claude-sonnet-5-6",
			usage: TokenUsage{InputTokens: 1_000_000, OutputTokens: 1_000_000, CacheCreation5mTokens: 1_000_000, CacheCreation1hTokens: 1_000_000, CacheReadInputTokens: 1_000_000},
			// 1M each: $2 + $10 + $2.50 + $4 + $0.10 = $18.60
			wantUSD: 18.60,
			wantOK:  true,
		},
		{
			name:  "sonnet-5-5 all five rates",
			model: "claude-sonnet-5-5",
			usage: TokenUsage{InputTokens: 1_000_000, OutputTokens: 1_000_000, CacheCreation5mTokens: 1_000_000, CacheCreation1hTokens: 1_000_000, CacheReadInputTokens: 1_000_000},
			// 1M each: $2 + $10 + $2.50 + $4 + $0.10 = $18.60
			wantUSD: 18.60,
			wantOK:  true,
		},
		{
			name:  "fable-5-2 all five rates",
			model: "claude-fable-5-2",
			usage: TokenUsage{InputTokens: 1_000_000, OutputTokens: 1_000_000, CacheCreation5mTokens: 1_000_000, CacheCreation1hTokens: 1_000_000, CacheReadInputTokens: 1_000_000},
			// 1M each: $8 + $40 + $10 + $16 + $0.20 = $74.20
			wantUSD: 74.20,
			wantOK:  true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := Cost(tc.model, tc.usage)
			if ok != tc.wantOK {
				t.Errorf("priced=%v, want %v", ok, tc.wantOK)
			}
			if math.Abs(got-tc.wantUSD) > 1e-9 {
				t.Errorf("usd=%v, want %v", got, tc.wantUSD)
			}
		})
	}
}

func TestCost_sonnet5NotZero(t *testing.T) {
	// Regression for agent-teams-grft.20: claude-sonnet-5 usage previously
	// priced to (0, false) because the table had no matching key.
	usd, ok := Cost("claude-sonnet-5", TokenUsage{InputTokens: 55365, OutputTokens: 24764})
	if !ok {
		t.Fatal("expected priced=true for claude-sonnet-5")
	}
	if usd <= 0 {
		t.Errorf("expected non-zero cost for claude-sonnet-5, got %v", usd)
	}
}

func TestCost_unknownModel(t *testing.T) {
	usd, ok := Cost("claude-unknown-99", TokenUsage{InputTokens: 1_000_000})
	if ok {
		t.Error("expected priced=false for unknown model")
	}
	if usd != 0 {
		t.Errorf("expected usd=0 for unknown model, got %v", usd)
	}
}

func TestCost_cacheCreationSplitPath(t *testing.T) {
	// When 5m+1h split is present, price via the split (NOT via the total).
	// Opus: cw5m=$6.25/M, cw1h=$10/M
	// 1M 5m-tokens: $6.25; 1M 1h-tokens: $10 → total cache creation cost = $16.25
	u := TokenUsage{
		CacheCreationInputTokens: 2_000_000, // total = 5m + 1h
		CacheCreation5mTokens:    1_000_000,
		CacheCreation1hTokens:    1_000_000,
	}
	got, ok := Cost("claude-opus-4-8", u)
	if !ok {
		t.Fatal("expected priced=true")
	}
	want := 16.25
	if math.Abs(got-want) > 1e-9 {
		t.Errorf("split path: got %v, want %v", got, want)
	}
}

func TestCost_cacheCreationFallbackFloor(t *testing.T) {
	// When 5m+1h split is absent (both zero) but CacheCreationInputTokens > 0,
	// price the total at the 5m rate as a conservative floor.
	// Opus: cw5m=$6.25/M → 2M×$6.25 = $12.50
	u := TokenUsage{
		CacheCreationInputTokens: 2_000_000,
		CacheCreation5mTokens:    0,
		CacheCreation1hTokens:    0,
	}
	got, ok := Cost("claude-opus-4-8", u)
	if !ok {
		t.Fatal("expected priced=true")
	}
	want := 12.50
	if math.Abs(got-want) > 1e-9 {
		t.Errorf("fallback floor: got %v, want %v", got, want)
	}
}

func TestCost_noDoubleCount(t *testing.T) {
	// When the split path is taken, CacheCreationInputTokens must NOT also
	// be added — only the split fields contribute to cache creation cost.
	// Opus: 1M 5m + 1M 1h = $16.25. If total (2M) were double-counted at
	// any rate, the result would exceed $16.25.
	u := TokenUsage{
		CacheCreationInputTokens: 2_000_000,
		CacheCreation5mTokens:    1_000_000,
		CacheCreation1hTokens:    1_000_000,
	}
	got, _ := Cost("claude-opus-4-8", u)
	// Double-counting at cw5m rate would yield 2M×6.25 + 1M×6.25 + 1M×10 = 28.75
	// Correct result is 16.25 (split only).
	if got > 16.25+1e-9 {
		t.Errorf("double-count detected: got %v, want ≤16.25", got)
	}
}

func TestIsPriced(t *testing.T) {
	if !IsPriced("claude-opus-4-8") {
		t.Error("claude-opus-4-8 should be priced")
	}
	if !IsPriced("claude-haiku-4-5-20251001") {
		t.Error("claude-haiku-4-5-20251001 should match claude-haiku-4-5 prefix")
	}
	if !IsPriced("claude-sonnet-5") {
		t.Error("claude-sonnet-5 should be priced")
	}
	if IsPriced("claude-unknown-99") {
		t.Error("claude-unknown-99 should not be priced")
	}
}

func TestCost_providerPrefixedModel(t *testing.T) {
	u := TokenUsage{InputTokens: 1000, OutputTokens: 1000}
	for dotted, dashed := range map[string]string{
		"anthropic/claude-sonnet-5.5": "claude-sonnet-5-5",
		"anthropic/claude-opus-5.6":   "claude-opus-5-6",
		"anthropic/claude-fable-5.2":  "claude-fable-5-2",
		"anthropic/claude-haiku-5.5":  "claude-haiku-5-5",
	} {
		want, okP := Cost(dashed, u)
		got, okQ := Cost(dotted, u)
		if !okP || !okQ || got != want || got <= 0 {
			t.Errorf("%s should price like %s: want=%v/%v got=%v/%v", dotted, dashed, want, okP, got, okQ)
		}
	}
	if _, ok := Cost("anthropic/claude-unknown-9", u); ok {
		t.Error("unknown prefixed model must stay unpriced")
	}
}

// Map iteration order is random, so repeat to catch a first-hit lookup.
func TestCost_overlappingPrefixes(t *testing.T) {
	u := TokenUsage{InputTokens: 1_000_000}
	for model, want := range map[string]float64{
		"claude-sonnet-5":            3,
		"claude-sonnet-5-20260315":   3,
		"claude-sonnet-5-5":          2,
		"claude-sonnet-5-6-20261201": 2,
		"claude-fable-5":             10,
		"claude-fable-5-2":           8,
	} {
		for range 200 {
			if got, ok := Cost(model, u); !ok || got != want {
				t.Errorf("Cost(%q) = %v/%v, want %v/true", model, got, ok, want)
				break
			}
		}
	}
}
