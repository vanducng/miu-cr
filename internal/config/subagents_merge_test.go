package config

import "testing"

func TestMergeReviewSubagentsLayersMaxBatchBytes(t *testing.T) {
	base := ReviewSubagents{MaxBatchBytes: 100}
	if got := MergeReviewSubagents(base, ReviewSubagents{}).MaxBatchBytes; got != 100 {
		t.Fatalf("unset override = %d, want the base value 100", got)
	}
	if got := MergeReviewSubagents(base, ReviewSubagents{MaxBatchBytes: 200}).MaxBatchBytes; got != 200 {
		t.Fatalf("override = %d, want 200", got)
	}
}
