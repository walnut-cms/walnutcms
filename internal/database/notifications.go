package database

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"gorm.io/gorm"
)

// Background loops that would otherwise poll the database sleep on a wake
// channel instead. A writer queues a PostgreSQL notification in the same
// transaction as its change, so the notification is delivered only on commit,
// and every replica wakes immediately. Each process holds one LISTEN session
// for all channels. Loops keep a long safety interval for notifications lost
// while that session reconnects.

const notificationListenerMaxBackoff = time.Minute

var (
	notificationMu   sync.RWMutex
	notificationSubs = map[string][]chan struct{}{}
)

// Subscribe returns a wake channel for a notification channel. Call it during
// package initialization: the listener subscribes to the channels registered
// when its session connects. A wake carries no payload and coalesces, so a
// subscriber must look for all pending work each time it wakes.
func Subscribe(channel string) <-chan struct{} {
	wake := make(chan struct{}, 1)
	notificationMu.Lock()
	notificationSubs[channel] = append(notificationSubs[channel], wake)
	notificationMu.Unlock()
	return wake
}

// Wake signals this process's subscribers without a database round trip. It
// never blocks.
func Wake(channel string) {
	notificationMu.RLock()
	defer notificationMu.RUnlock()
	for _, wake := range notificationSubs[channel] {
		signal(wake)
	}
}

// Notify wakes the subscribers of channel on every replica. Inside a
// transaction PostgreSQL delivers the notification only when it commits.
func Notify(db *gorm.DB, channel string) error {
	return db.Exec("SELECT pg_notify(?, '')", channel).Error
}

// RunNotificationListener holds the process's LISTEN session until ctx ends,
// reconnecting with backoff. Every subscriber wakes after each (re)connect so
// work queued while the session was down is picked up.
func RunNotificationListener(ctx context.Context) {
	runNotificationListener(ctx, CurrentURL)
}

func runNotificationListener(ctx context.Context, databaseURL func() string) {
	backoff := time.Second
	for ctx.Err() == nil {
		connected, err := listenForNotifications(ctx, databaseURL())
		if ctx.Err() != nil {
			return
		}
		if connected {
			backoff = time.Second
		}
		slog.Warn("Database notification listener reconnecting", "error", err)
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		backoff = min(backoff*2, notificationListenerMaxBackoff)
	}
}

func listenForNotifications(ctx context.Context, databaseURL string) (bool, error) {
	config, err := ParseConnConfig(databaseURL)
	if err != nil {
		return false, err
	}
	conn, err := pgx.ConnectConfig(ctx, config)
	if err != nil {
		return false, err
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = conn.Close(closeCtx)
	}()
	for _, channel := range subscribedChannels() {
		if _, err := conn.Exec(ctx, "LISTEN "+pgx.Identifier{channel}.Sanitize()); err != nil {
			return false, err
		}
	}
	wakeAll()
	for {
		notification, err := conn.WaitForNotification(ctx)
		if err != nil {
			return true, err
		}
		Wake(notification.Channel)
	}
}

func subscribedChannels() []string {
	notificationMu.RLock()
	defer notificationMu.RUnlock()
	channels := make([]string, 0, len(notificationSubs))
	for channel := range notificationSubs {
		channels = append(channels, channel)
	}
	return channels
}

func wakeAll() {
	notificationMu.RLock()
	defer notificationMu.RUnlock()
	for _, subscribers := range notificationSubs {
		for _, wake := range subscribers {
			signal(wake)
		}
	}
}

func signal(wake chan struct{}) {
	select {
	case wake <- struct{}{}:
	default:
	}
}
