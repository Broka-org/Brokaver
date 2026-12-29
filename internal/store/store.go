package store

import (
	"context"
	"embed"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed *.sql
var migrations embed.FS

type DB interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

func Open(ctx context.Context, dsn string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	cfg.MaxConnIdleTime = 5 * time.Minute
	cfg.ConnConfig.RuntimeParams["timezone"] = "UTC"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(4732001); CREATE TABLE IF NOT EXISTS migrations(name text PRIMARY KEY, applied timestamptz DEFAULT now())"); err != nil {
			return err
		}
		files, err := migrations.ReadDir(".")
		if err != nil {
			return err
		}
		for _, f := range files {
			var done bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM migrations WHERE name=$1)", f.Name()).Scan(&done); err != nil {
				return err
			}
			if done {
				continue
			}
			b, err := migrations.ReadFile(f.Name())
			if err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, string(b)); err != nil {
				return fmt.Errorf("%s: %w", f.Name(), err)
			}
			if _, err = tx.Exec(ctx, "INSERT INTO migrations(name) VALUES($1)", f.Name()); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		pool.Close()
		return nil, err
	}
	return pool, nil
}
