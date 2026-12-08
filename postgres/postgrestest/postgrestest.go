package postgrestest

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/SarkisjanovJanik/tower/postgres"
)

const image = "postgres:16-alpine"

type DB struct {
	Pool      *pgxpool.Pool
	container *tcpostgres.PostgresContainer
}

func Start(ctx context.Context) (*DB, error) {
	container, err := tcpostgres.Run(ctx, image,
		tcpostgres.WithDatabase("tower"),
		tcpostgres.WithUsername("tower"),
		tcpostgres.WithPassword("tower"),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(60*time.Second),
		),
	)
	if err != nil {
		return nil, fmt.Errorf("postgrestest: start container (is Docker running?): %w", err)
	}
	db := &DB{container: container}
	dsn, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("postgrestest: connection string: %w", err)
	}
	db.Pool, err = pgxpool.New(ctx, dsn)
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("postgrestest: connect: %w", err)
	}
	if err := postgres.Migrate(ctx, db.Pool); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func (db *DB) Close() {
	if db.Pool != nil {
		db.Pool.Close()
	}
	if db.container != nil {
		_ = testcontainers.TerminateContainer(db.container)
	}
}
