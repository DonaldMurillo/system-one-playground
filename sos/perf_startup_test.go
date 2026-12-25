package sos

import (
	"testing"
	"time"
)

// TestAllLazyRegexpsCompile guarantees that deferring regex compilation via
// mustCompileLazy never hides an invalid pattern until runtime.
func TestAllLazyRegexpsCompile(t *testing.T) {
	lazyRegexpRegistryMu.Lock()
	regs := append([]*lazyRegexp(nil), lazyRegexpRegistry...)
	lazyRegexpRegistryMu.Unlock()

	if len(regs) < 100 {
		t.Fatalf("expected at least 100 lazy regexes registered, got %d", len(regs))
	}
	for i, lr := range regs {
		re := lr.Regexp()
		if re == nil {
			t.Fatalf("lazy regex #%d (%q) returned nil", i, lr.pattern)
		}
	}
}

// TestCompilerPass1Latency ensures Pass-1 English compilation stays well within
// interactive sub-frame latency budgets even for complex multi-step pipelines.
func TestCompilerPass1Latency(t *testing.T) {
	cases := []struct {
		name      string
		src       string
		maxBudget time.Duration
	}{
		{
			name:      "simple_1line",
			src:       `show "hello world"`,
			maxBudget: 25 * time.Millisecond,
		},
		{
			name:      "medium_csv_pipeline",
			src:       "Read sales.csv, keep rows where amount is above 500, sort by amount descending, and save to big_sales.csv.",
			maxBudget: 50 * time.Millisecond,
		},
		{
			name:      "complex_office_pipeline",
			src:       "Open inbox.mbox, extract attachments into ./att, read customers.csv, deduplicate by fuzzy company name, join with orders.csv on customer_id, compute total revenue per region, validate that email is not empty and amount > 0, save to report.xlsx, and store in catalog table clean_customers keyed by customer_id.",
			maxBudget: 75 * time.Millisecond,
		},
	}

	// Warm lazy regexes once before timing steady-state latency.
	for _, tc := range cases {
		_ = BuildIntentGraph(tc.src, nil)
		_, _ = Parse(tc.src)
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			const iters = 20
			t0 := time.Now()
			for i := 0; i < iters; i++ {
				_ = BuildIntentGraph(tc.src, nil)
				_, _ = Parse(tc.src)
			}
			avg := time.Since(t0) / iters
			t.Logf("%s steady-state avg: %v", tc.name, avg)
			if avg > tc.maxBudget {
				t.Fatalf("%s avg latency %v exceeded budget %v", tc.name, avg, tc.maxBudget)
			}
		})
	}
}

func BenchmarkBuildIntentGraphMedium(b *testing.B) {
	src := "Read sales.csv, keep rows where amount is above 500, sort by amount descending, and save to big_sales.csv."
	_ = BuildIntentGraph(src, nil)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = BuildIntentGraph(src, nil)
	}
}

func BenchmarkBuildIntentGraphComplexOffice(b *testing.B) {
	src := "Open inbox.mbox, extract attachments into ./att, read customers.csv, deduplicate by fuzzy company name, join with orders.csv on customer_id, compute total revenue per region, validate that email is not empty and amount > 0, save to report.xlsx, and store in catalog table clean_customers keyed by customer_id."
	_ = BuildIntentGraph(src, nil)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = BuildIntentGraph(src, nil)
	}
}
