package main

import (
	"context"
	"testing"
	"time"

	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/calendar"
	"github.com/krish-vj/yubi-challenge-p1-bond-pricing-engine/src/engine"
)

func TestBuildStressBatchSmoke(t *testing.T) {
	jobs := buildStressBatch(50, calendar.MustDate(2026, time.April, 15))
	if len(jobs) != 50 {
		t.Fatalf("expected 50 jobs, got %d", len(jobs))
	}
	out := engine.Run(context.Background(), jobs, nil, 2)
	if out.Summary.SuccessCount != 50 || out.Summary.ErrorCount != 0 {
		t.Fatalf("expected 50 successes, got %+v", out.Summary)
	}
}
