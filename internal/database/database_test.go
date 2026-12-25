package database

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestQueryLoggerRedactsBoundValuesOnFailure(t *testing.T) {
	for _, debug := range []bool{false, true} {
		t.Run(map[bool]string{false: "warning", true: "debug"}[debug], func(t *testing.T) {
			var output bytes.Buffer
			db, err := gorm.Open(postgres.Open("host=127.0.0.1 dbname=unused"), &gorm.Config{
				Logger: newQueryLogger(slog.New(slog.NewTextHandler(&output, nil))),
				DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true,
			})
			if err != nil {
				t.Fatal(err)
			}
			sqlDB, _ := db.DB()
			t.Cleanup(func() { _ = sqlDB.Close() })
			if err := db.Callback().Create().After("gorm:create").Register("test:write_failure", func(tx *gorm.DB) {
				tx.AddError(errors.New("synthetic write failure"))
			}); err != nil {
				t.Fatal(err)
			}
			if debug {
				db = db.Debug()
			}
			row := struct {
				PasswordHash string
				Email        string
			}{"AUDIT_SECRET_PASSWORD_HASH", "private-person@example.test"}
			if err := db.Table("users").Create(&row).Error; err == nil {
				t.Fatal("expected injected write failure")
			}
			logged := output.String()
			if !strings.Contains(logged, "INSERT INTO") || !strings.Contains(logged, "$1") || !strings.Contains(logged, "synthetic write failure") {
				t.Fatalf("expected failed parameterized SQL, got %s", logged)
			}
			for _, secret := range []string{row.PasswordHash, row.Email} {
				if strings.Contains(logged, secret) {
					t.Fatal("query log leaked a bound value")
				}
			}
		})
	}
}

// A server that accepts the connection and then stalls the handshake must not
// hold up shutdown: ending ctx cancels the attempt in progress.
func TestConnectWithRetryCancelsAStalledConnectionAttempt(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer listener.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		connection, acceptErr := listener.Accept()
		if acceptErr == nil {
			accepted <- connection
		}
	}()
	defer func() {
		select {
		case connection := <-accepted:
			_ = connection.Close()
		default:
		}
	}()

	databaseURL := "postgres://user:pass@" + listener.Addr().String() + "/db?sslmode=disable&connect_timeout=0"
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- ConnectWithRetry(ctx, func(ctx context.Context) error {
			db, openErr := OpenWithPool(ctx, databaseURL, 1, 1, time.Minute, time.Minute)
			if openErr == nil {
				if sqlDB, dbErr := db.DB(); dbErr == nil {
					_ = sqlDB.Close()
				}
			}
			return openErr
		})
	}()

	select {
	case connection := <-accepted:
		accepted <- connection
	case <-time.After(5 * time.Second):
		t.Fatal("connection attempt did not reach the stalled server")
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected the cancelled connection attempt to fail")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancelling ctx did not stop the stalled connection attempt")
	}
}
