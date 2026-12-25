package database

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

var (
	connectionMu       sync.RWMutex
	DB                 *gorm.DB
	currentDatabaseURL string
)

func Connect(databaseURL string) error {
	return ConnectWithPool(context.Background(), databaseURL, 25, 5, 30*time.Minute, 5*time.Minute)
}

// ConnectWithPool replaces the process-wide connection. ctx bounds only the
// initial connection check, not the pool's lifetime.
func ConnectWithPool(ctx context.Context, databaseURL string, maxOpen, maxIdle int, maxLifetime, maxIdleTime time.Duration) error {
	db, err := OpenWithPool(ctx, databaseURL, maxOpen, maxIdle, maxLifetime, maxIdleTime)
	if err != nil {
		return err
	}
	connectionMu.Lock()
	DB = db
	currentDatabaseURL = databaseURL
	connectionMu.Unlock()
	slog.Info("Database connected successfully")
	return nil
}

var applicationName atomic.Value

// SetApplicationName labels every connection this process opens afterwards
// in pg_stat_activity. An application_name in the database URL takes
// precedence.
func SetApplicationName(name string) {
	applicationName.Store(name)
}

// ParseConnConfig parses a database URL and applies the process application
// name, so pools and dedicated sessions are attributed consistently.
func ParseConnConfig(databaseURL string) (*pgx.ConnConfig, error) {
	config, err := pgx.ParseConfig(databaseURL)
	if err != nil {
		return nil, err
	}
	if name, _ := applicationName.Load().(string); name != "" && config.RuntimeParams["application_name"] == "" {
		config.RuntimeParams["application_name"] = name
	}
	return config, nil
}

const (
	connectRetryMinBackoff = time.Second
	connectRetryMaxBackoff = 30 * time.Second
)

// ConnectWithRetry calls connect until it succeeds or ctx ends, backing off
// between attempts. connect receives ctx so ending it also cancels an attempt
// in progress, such as a handshake with a server that stopped responding. It
// returns the last connection error when ctx ends.
func ConnectWithRetry(ctx context.Context, connect func(context.Context) error) error {
	backoff := connectRetryMinBackoff
	for {
		err := connect(ctx)
		if err == nil {
			return nil
		}
		slog.Warn("Database unavailable; retrying", "error", err, "retry_in", backoff)
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return err
		case <-timer.C:
		}
		backoff = min(backoff*2, connectRetryMaxBackoff)
	}
}

// ReturningID makes a bulk update or delete load the IDs it changed into its
// model slice.
var ReturningID = clause.Returning{Columns: []clause.Column{{Name: "id"}}}

// OpenWithPool creates an independent database pool without replacing the
// process-wide connection. Long-running maintenance work uses this so its
// lease remains available while the primary pool is closed and reconnected.
// ctx bounds only the initial connection check, not the pool's lifetime.
func OpenWithPool(ctx context.Context, databaseURL string, maxOpen, maxIdle int, maxLifetime, maxIdleTime time.Duration) (*gorm.DB, error) {
	config, err := ParseConnConfig(databaseURL)
	if err != nil {
		return nil, err
	}
	sqlDB := stdlib.OpenDB(*config)
	// The explicit Ping below reports connection failures. GORM's own ping
	// would log them through a formatter that cannot encode pgx errors.
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{
		Logger:               newQueryLogger(slog.Default()),
		DisableAutomaticPing: true,
		// A lone write is one statement, which PostgreSQL already applies
		// atomically. GORM's wrapping BEGIN and COMMIT would add two round
		// trips to each. Work that needs several statements to succeed
		// together opens its own Transaction, including any Create that also
		// saves associations.
		SkipDefaultTransaction: true,
	})
	if err != nil {
		_ = sqlDB.Close()
		return nil, err
	}
	sqlDB.SetMaxOpenConns(maxOpen)
	sqlDB.SetMaxIdleConns(maxIdle)
	sqlDB.SetConnMaxLifetime(maxLifetime)
	sqlDB.SetConnMaxIdleTime(maxIdleTime)
	if err := sqlDB.PingContext(ctx); err != nil {
		_ = sqlDB.Close()
		return nil, err
	}
	return db, nil
}

// newQueryLogger writes GORM's failed-query records through structured
// logging. Warning level still logs failed SQL, so placeholders are always
// retained: error logs never interpolate bound secrets or PII.
func newQueryLogger(target *slog.Logger) logger.Interface {
	return failedQueryLogger{logger.NewSlogLogger(target, logger.Config{
		LogLevel:                  logger.Warn,
		IgnoreRecordNotFoundError: true,
		ParameterizedQueries:      true,
	})}
}

// failedQueryLogger skips successful queries before GORM formats their SQL,
// duration, and attributes for a record that would then be dropped.
type failedQueryLogger struct {
	logger.Interface
}

func (l failedQueryLogger) LogMode(level logger.LogLevel) logger.Interface {
	inner := l.Interface.LogMode(level)
	if level >= logger.Info {
		// Query tracing was asked for, such as with db.Debug().
		return inner
	}
	return failedQueryLogger{inner}
}

func (l failedQueryLogger) Trace(ctx context.Context, begin time.Time, query func() (string, int64), err error) {
	if err == nil || errors.Is(err, gorm.ErrRecordNotFound) {
		return
	}
	l.Interface.Trace(ctx, begin, query, err)
}

// ParamsFilter forwards to the wrapped logger, which keeps bound values out
// of logged SQL. GORM looks for it by type assertion, so embedding the
// interface does not expose it.
func (l failedQueryLogger) ParamsFilter(ctx context.Context, sql string, params ...interface{}) (string, []interface{}) {
	if filter, ok := l.Interface.(gorm.ParamsFilter); ok {
		return filter.ParamsFilter(ctx, sql, params...)
	}
	return sql, nil
}

func Ping() error {
	sqlDB := SQLDB()
	if sqlDB == nil {
		return gorm.ErrInvalidDB
	}
	return sqlDB.Ping()
}

// SQLDB returns the process-wide connection pool, or nil before Connect.
func SQLDB() *sql.DB {
	db := GetDB()
	if db == nil {
		return nil
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil
	}
	return sqlDB
}

func GetDB() *gorm.DB {
	connectionMu.RLock()
	defer connectionMu.RUnlock()
	return DB
}

// CurrentURL returns the URL of the process-wide connection for components
// that need a dedicated session outside the pool, such as LISTEN.
func CurrentURL() string {
	connectionMu.RLock()
	defer connectionMu.RUnlock()
	return currentDatabaseURL
}

func connectionSnapshot() (*gorm.DB, string) {
	connectionMu.RLock()
	defer connectionMu.RUnlock()
	return DB, currentDatabaseURL
}
