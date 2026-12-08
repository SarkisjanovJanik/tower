package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func EnsureDailyPartitions(ctx context.Context, pool *pgxpool.Pool, from time.Time, days int) error {
	start := truncateToDay(from)
	for i := 0; i < days; i++ {
		day := start.AddDate(0, 0, i)
		sql := fmt.Sprintf(
			`CREATE TABLE IF NOT EXISTS %s PARTITION OF rounds FOR VALUES FROM ('%s') TO ('%s')`,
			PartitionName(day), day.Format(time.RFC3339), day.AddDate(0, 0, 1).Format(time.RFC3339),
		)
		if _, err := pool.Exec(ctx, sql); err != nil {
			return fmt.Errorf("postgres: create partition for %s: %w", day.Format(time.DateOnly), err)
		}
	}
	return nil
}

func PartitionName(t time.Time) string {
	return "rounds_" + truncateToDay(t).Format("20060102")
}

func truncateToDay(t time.Time) time.Time {
	u := t.UTC()
	return time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
}
