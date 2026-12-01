package meta

import (
	"errors"
	"strings"
	"testing"
)

func TestEvaluatedNeverReportsHealthyOnQueryError(t *testing.T) {
	signal := evaluated("pollers", errors.New(`column "last_attempt_at" does not exist`), false, "")
	if signal.Status != "unknown" {
		t.Fatalf("expected unknown when the query fails, got %q", signal.Status)
	}
	if !strings.Contains(signal.Detail, "last_attempt_at") {
		t.Fatalf("detail should carry the error, got %q", signal.Detail)
	}
}

func TestEvaluatedReflectsCondition(t *testing.T) {
	if s := evaluated("pollers", nil, true, "1 detenidos"); s.Status != "degraded" || s.Detail != "1 detenidos" {
		t.Fatalf("unexpected degraded signal: %+v", s)
	}
	if s := evaluated("pollers", nil, false, ""); s.Status != "healthy" {
		t.Fatalf("unexpected healthy signal: %+v", s)
	}
}

func TestStalePollersQueryUsesCheckpoints(t *testing.T) {
	// last_attempt_at vive en source_checkpoints, no en integrations.
	if !strings.Contains(stalePollersQuery, "source_checkpoints c") || !strings.Contains(stalePollersQuery, "c.last_attempt_at") {
		t.Fatalf("stale pollers query must read last_attempt_at from source_checkpoints: %s", stalePollersQuery)
	}
}
