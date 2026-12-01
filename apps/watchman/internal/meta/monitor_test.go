package meta

import (
	"errors"
	"strings"
	"testing"
	"time"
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

func TestShouldAlertHysteresis(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	yes, no := true, false
	cases := []struct {
		name      string
		unhealthy bool
		since     time.Duration
		alerted   *bool
		want      bool
	}{
		{"degradación breve no avisa", true, time.Minute, &no, false},
		{"degradación sostenida avisa", true, alertDwell, &no, true},
		{"ya avisada no se repite", true, time.Hour, &yes, false},
		{"recuperación breve no avisa", false, time.Minute, &yes, false},
		{"recuperación sostenida avisa", false, alertDwell, &yes, true},
		{"señal nueva sana no manda recuperado", false, time.Hour, nil, false},
		{"señal nueva degradada avisa al sostenerse", true, alertDwell, nil, true},
	}
	for _, c := range cases {
		if got := shouldAlert(c.unhealthy, now.Add(-c.since), c.alerted, now, alertDwell); got != c.want {
			t.Errorf("%s: shouldAlert=%v, want %v", c.name, got, c.want)
		}
	}
}
