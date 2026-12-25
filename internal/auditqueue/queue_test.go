package auditqueue

import (
	"errors"
	"sync"
	"testing"
)

func TestQueueSurvivesReopenAndAcknowledgesIdempotently(t *testing.T) {
	directory := t.TempDir()
	queue := New(directory)
	if err := queue.Put("a", []byte("original event")); err != nil {
		t.Fatal(err)
	}
	if err := queue.Put("b", []byte("next event")); err != nil {
		t.Fatal(err)
	}
	queue = New(directory)
	entries, err := queue.Batch("", 1)
	if err != nil || len(entries) != 1 || entries[0].ID != "a" || string(entries[0].Payload) != "original event" {
		t.Fatalf("reopen lost the event: %+v, %v", entries, err)
	}
	// Advance past a failed event without deleting it so later events can run.
	entries, err = queue.Batch("a", 1)
	if err != nil || len(entries) != 1 || entries[0].ID != "b" {
		t.Fatalf("cursor did not advance: %+v, %v", entries, err)
	}
	for range 2 {
		if err := queue.Delete("a"); err != nil {
			t.Fatal(err)
		}
	}
	entries, err = queue.Batch("", 100)
	if err != nil || len(entries) != 1 || entries[0].ID != "b" {
		t.Fatalf("acknowledgement removed the wrong event: %+v, %v", entries, err)
	}
}

func TestQueueCapacityPreservesExistingEventsAndReclaimsSpace(t *testing.T) {
	queue := New(t.TempDir())
	queue.maxBytes = 6
	if err := queue.Put("a", []byte("12345")); err != nil {
		t.Fatal(err)
	}
	if err := queue.Put("b", []byte("x")); !errors.Is(err, ErrFull) {
		t.Fatalf("expected full queue, got %v", err)
	}
	if err := queue.Put("a", []byte("changed")); err == nil {
		t.Fatal("overwrote an existing event")
	}
	if err := queue.Delete("a"); err != nil {
		t.Fatal(err)
	}
	if err := queue.Put("b", []byte("12345")); err != nil {
		t.Fatalf("deleted event did not reclaim capacity: %v", err)
	}
}

func TestQueueConcurrentWritersDoNotLoseEvents(t *testing.T) {
	directory := t.TempDir()
	var writers sync.WaitGroup
	for _, id := range []string{"a", "b", "c", "d"} {
		writers.Go(func() {
			if err := New(directory).Put(id, []byte(id)); err != nil {
				t.Error(err)
			}
		})
	}
	writers.Wait()
	entries, err := New(directory).Batch("", 100)
	if err != nil || len(entries) != 4 {
		t.Fatalf("concurrent events lost: %+v, %v", entries, err)
	}
}

func TestStatsSurviveReopenAndTrackAcknowledgement(t *testing.T) {
	directory := t.TempDir()
	queue := New(directory)
	if err := queue.Put("a", []byte("payload")); err != nil {
		t.Fatal(err)
	}
	stats, err := New(directory).Stats()
	if err != nil || stats.Events != 1 || stats.Bytes != 8 || stats.CapacityBytes != 64<<20 {
		t.Fatalf("invalid persisted stats: %+v, %v", stats, err)
	}
	if err := queue.Delete("a"); err != nil {
		t.Fatal(err)
	}
	stats, err = queue.Stats()
	if err != nil || stats.Events != 0 || stats.Bytes != 0 {
		t.Fatalf("stale stats: %+v, %v", stats, err)
	}
}
