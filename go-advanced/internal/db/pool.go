// internal/db/pool.go
package db

import (
    "context"
    "fmt"
    "time"

    "github.com/jackc/pgx/v5/pgxpool"
)

// NewPool creates a connection pool with production-ready defaults.
// connString format: "postgres://user:pass@host:5432/dbname?sslmode=disable"
func NewPool(ctx context.Context, connString string) (*pgxpool.Pool, error) {
    config, err := pgxpool.ParseConfig(connString)
    if err != nil {
        return nil, fmt.Errorf("parse db config: %w", err)
    }

    // Pool tuning
    config.MaxConns = 20                       // max concurrent connections
    config.MinConns = 5                        // keep at least 5 warm
    config.MaxConnLifetime = 30 * time.Minute  // recycle connections to pick up DNS changes
    config.MaxConnIdleTime = 5 * time.Minute   // close idle connections after 5m
    config.HealthCheckPeriod = 30 * time.Second

    pool, err := pgxpool.NewWithConfig(ctx, config)
    if err != nil {
        return nil, fmt.Errorf("create pool: %w", err)
    }

    // Verify connectivity
    if err := pool.Ping(ctx); err != nil {
        pool.Close()
        return nil, fmt.Errorf("ping db: %w", err)
    }

    return pool, nil
}