// Package db wraps the two connection pools and the migrations.
//
// Sys  – owner role, bypasses RLS. Only for system jobs, login lookup and super admin.
// App  – role teamguess_app, RLS enabled. Every query runs in InTenant with app.tenant_id set.
package db

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"log/slog"
	"runtime"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

// minAppConns: minimum size of the app pool (Postgres allows 100 connections by default).
const minAppConns = 16

//go:embed migrations/*.sql
var migrations embed.FS

type DB struct {
	Sys *pgxpool.Pool
	App *pgxpool.Pool
}

func Open(ctx context.Context, sysURL, appURL string) (*DB, error) {
	sys, err := pgxpool.New(ctx, sysURL)
	if err != nil {
		return nil, fmt.Errorf("sys pool: %w", err)
	}
	if err := sys.Ping(ctx); err != nil {
		return nil, fmt.Errorf("sys ping: %w", err)
	}
	cfg, err := pgxpool.ParseConfig(appURL)
	if err != nil {
		return nil, fmt.Errorf("app pool: %w", err)
	}
	// pgx default = number of CPUs (min. 4) – too few on small nodes: if some transactions wait on
	// locks, all other requests stall. Freely configurable via pool_max_conns in the URL.
	if !strings.Contains(appURL, "pool_max_conns") && cfg.MaxConns < minAppConns {
		cfg.MaxConns = minAppConns
	}
	app, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("app pool: %w", err)
	}
	slog.Info("db pool", "appMaxConns", cfg.MaxConns, "cpus", runtime.NumCPU())
	return &DB{Sys: sys, App: app}, nil
}

func (d *DB) Close() {
	d.Sys.Close()
	d.App.Close()
}

func (d *DB) Migrate(ctx context.Context) error {
	sqlDB := stdlib.OpenDBFromPool(d.Sys)
	defer func(s *sql.DB) { _ = s.Close() }(sqlDB)
	goose.SetBaseFS(migrations)
	if err := goose.SetDialect("postgres"); err != nil {
		return err
	}
	// WithAllowMissing: migrations developed in parallel branches may be applied out of order (e.g. 00019
	// before 00018); every migration is still applied exactly once.
	return goose.UpContext(ctx, sqlDB, "migrations", goose.WithAllowMissing())
}

// InTenant runs fn in a transaction of the RLS pool with the tenant set.
func (d *DB) InTenant(ctx context.Context, tenantID uuid.UUID, fn func(tx pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, d.App, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT set_config('app.tenant_id', $1, true)", tenantID.String()); err != nil {
			return err
		}
		return fn(tx)
	})
}

// InSys runs fn in a transaction of the owner pool (without RLS).
func (d *DB) InSys(ctx context.Context, fn func(tx pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, d.Sys, fn)
}
