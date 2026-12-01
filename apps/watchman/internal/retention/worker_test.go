package retention

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"
)

type stubStore struct {
	purged int64
	err    error
}

func (s *stubStore) PurgeOldEvents(ctx context.Context, retentionDays int) (int64, error) {
	return s.purged, s.err
}

func TestRetentionWorkerPurgesEvents(t *testing.T) {
	store := &stubStore{purged: 42}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	worker := NewWorker(store, nil, 90, 10*time.Millisecond, logger)

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()

	worker.Start(ctx)

	if store.purged != 42 {
		t.Fatalf("expected 42 purged events, got %d", store.purged)
	}
}

func TestRetentionWorkerDisabled(t *testing.T) {
	store := &stubStore{purged: 0}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	worker := NewWorker(store, nil, 0, 10*time.Millisecond, logger)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Millisecond)
	defer cancel()

	worker.Start(ctx)
}

type recordingSender struct{ messages []string }

func (s *recordingSender) Send(ctx context.Context, text string) (int64, int, error) {
	s.messages = append(s.messages, text)
	return 1, 200, nil
}

func TestRetentionWorkerAlertsWhenPurgeFails(t *testing.T) {
	store := &stubStore{err: errors.New("violates foreign key constraint")}
	sender := &recordingSender{}
	worker := NewWorker(store, sender, 90, time.Hour, slog.New(slog.NewTextHandler(io.Discard, nil)))

	worker.purge(context.Background())

	if len(sender.messages) != 1 {
		t.Fatalf("expected one failure alert, got %d", len(sender.messages))
	}
	if !strings.Contains(sender.messages[0], "foreign key") {
		t.Fatalf("alert should include the error, got %q", sender.messages[0])
	}
}
