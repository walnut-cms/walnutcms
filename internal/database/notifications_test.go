package database

import (
	"context"
	"errors"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/walnut-cms/walnutcms/internal/testdatabase"
)

const testNotificationChannel = "walnut_test_notification"

var testNotificationWake = Subscribe(testNotificationChannel)

const testPayloadChannel = "walnut_test_payload"

var (
	testPayloads = make(chan string, 4)
	testResyncs  = make(chan struct{}, 4)
)

func init() {
	SubscribeFunc(testPayloadChannel, func(payload string) { testPayloads <- payload }, func() { signal(testResyncs) })
}

func drainTestNotificationWake() {
	for {
		select {
		case <-testNotificationWake:
		default:
			return
		}
	}
}

func awaitTestNotificationWake(timeout time.Duration) bool {
	select {
	case <-testNotificationWake:
		return true
	case <-time.After(timeout):
		return false
	}
}

func TestLocalWakeReachesSubscribersWithoutBlocking(t *testing.T) {
	drainTestNotificationWake()
	Wake(testNotificationChannel)
	Wake(testNotificationChannel)
	if !awaitTestNotificationWake(time.Second) {
		t.Fatal("local wake did not reach the subscriber")
	}
	if awaitTestNotificationWake(50 * time.Millisecond) {
		t.Fatal("repeated wakes were not coalesced")
	}
}

func TestNotificationListenerWakesOnlyForCommittedWork(t *testing.T) {
	databaseURL := testdatabase.IsolatedURL(t)
	db, err := gorm.Open(postgres.Open(databaseURL), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if sqlDB, err := db.DB(); err == nil {
		t.Cleanup(func() { _ = sqlDB.Close() })
	}

	drainTestNotificationWake()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go runNotificationListener(ctx, func() string { return databaseURL })
	// Subscribing wakes every subscriber once so work queued while the
	// listener was down is not missed.
	if !awaitTestNotificationWake(15 * time.Second) {
		t.Fatal("listener did not wake subscribers after subscribing")
	}

	notify := func(tx *gorm.DB) error { return Notify(tx, testNotificationChannel) }
	rollback := errors.New("discard queued work")
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := notify(tx); err != nil {
			return err
		}
		return rollback
	}); !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	if awaitTestNotificationWake(500 * time.Millisecond) {
		t.Fatal("rolled-back work woke a subscriber")
	}

	if err := db.Transaction(notify); err != nil {
		t.Fatal(err)
	}
	if !awaitTestNotificationWake(5 * time.Second) {
		t.Fatal("committed work did not wake a subscriber")
	}

	select {
	case <-testResyncs:
	default:
		t.Fatal("connecting did not tell the payload subscriber to resync")
	}
	if err := NotifyPayload(db, testPayloadChannel, "sender site"); err != nil {
		t.Fatal(err)
	}
	select {
	case payload := <-testPayloads:
		if payload != "sender site" {
			t.Fatalf("payload = %q", payload)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the payload was not delivered")
	}
}
