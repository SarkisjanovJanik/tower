package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SarkisjanovJanik/tower/game"
	"github.com/SarkisjanovJanik/tower/money"
	"github.com/SarkisjanovJanik/tower/service"
)

type Store struct {
	pool *pgxpool.Pool
}

var _ service.Repository = (*Store)(nil)

func New(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

const selectRound = `
SELECT id::text, created_at, player_id, idempotency_key, difficulty, bet_cents, server_seed,
       client_seed, level, picks, game_status, payout_cents, wallet_status, version, updated_at
FROM rounds`

func (s *Store) CreateRound(ctx context.Context, rec service.Record) (service.Record, bool, error) {
	if err := rec.Validate(); err != nil {
		return service.Record{}, false, err
	}
	if rec.WalletStatus != service.DebitPending || rec.Version != 0 {
		return service.Record{}, false, fmt.Errorf("%w: a new round must be %s at version 0",
			service.ErrInvalidRecord, service.DebitPending)
	}
	var stored service.Record
	created := false
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			INSERT INTO round_idempotency (player_id, idempotency_key, round_id, round_created_at)
			VALUES ($1, $2, $3::uuid, $4)
			ON CONFLICT DO NOTHING`,
			rec.PlayerID, rec.IdempotencyKey, rec.ID, rec.CreatedAt)
		if err != nil {
			return fmt.Errorf("postgres: insert idempotency key: %w", err)
		}
		if tag.RowsAffected() == 0 {
			var roundID string
			var createdAt time.Time
			err := tx.QueryRow(ctx, `
				SELECT round_id::text, round_created_at FROM round_idempotency
				WHERE player_id = $1 AND idempotency_key = $2`,
				rec.PlayerID, rec.IdempotencyKey).Scan(&roundID, &createdAt)
			if err != nil {
				return fmt.Errorf("postgres: read idempotency key: %w", err)
			}
			stored, err = getRound(ctx, tx, rec.PlayerID, roundID, createdAt)
			return err
		}

		tag, err = tx.Exec(ctx, `
			INSERT INTO active_rounds (player_id, round_id, round_created_at)
			VALUES ($1, $2::uuid, $3)
			ON CONFLICT DO NOTHING`,
			rec.PlayerID, rec.ID, rec.CreatedAt)
		if err != nil {
			return fmt.Errorf("postgres: insert active round: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return service.ErrActiveRoundExists
		}

		g := rec.Game
		_, err = tx.Exec(ctx, `
			INSERT INTO rounds (id, created_at, player_id, idempotency_key, difficulty, bet_cents,
			                    server_seed, client_seed, level, picks, game_status, payout_cents,
			                    wallet_status, version, updated_at)
			VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)`,
			rec.ID, rec.CreatedAt, rec.PlayerID, rec.IdempotencyKey, string(g.Difficulty), int64(g.Bet),
			g.ServerSeed, g.ClientSeed, g.Level, toInt16s(g.Picks), string(g.Status), int64(g.Payout),
			string(rec.WalletStatus), rec.Version, rec.UpdatedAt)
		if err != nil {
			return fmt.Errorf("postgres: insert round: %w", err)
		}
		stored, created = rec, true
		return nil
	})
	if err != nil {
		return service.Record{}, false, err
	}
	return stored, created, nil
}

func (s *Store) GetRound(ctx context.Context, playerID, roundID string) (service.Record, error) {
	var createdAt time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT round_created_at FROM round_idempotency
		WHERE player_id = $1 AND round_id = $2::uuid`,
		playerID, roundID).Scan(&createdAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return service.Record{}, service.ErrRoundNotFound
	}
	if err != nil {
		return service.Record{}, fmt.Errorf("postgres: locate round: %w", err)
	}
	return getRound(ctx, s.pool, playerID, roundID, createdAt)
}

func (s *Store) UpdateRound(ctx context.Context, prev, next service.Record) (service.Record, error) {
	next.Version = prev.Version + 1
	if err := service.ValidateTransition(prev, next); err != nil {
		return service.Record{}, err
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		g := next.Game
		tag, err := tx.Exec(ctx, `
			UPDATE rounds
			SET level = $1, picks = $2, game_status = $3, payout_cents = $4, wallet_status = $5,
			    version = $6, updated_at = $7
			WHERE id = $8::uuid AND created_at = $9 AND player_id = $10
			  AND version = $11 AND wallet_status = $12 AND game_status = $13 AND level = $14`,
			g.Level, toInt16s(g.Picks), string(g.Status), int64(g.Payout), string(next.WalletStatus),
			next.Version, next.UpdatedAt, next.ID, next.CreatedAt, next.PlayerID,
			prev.Version, string(prev.WalletStatus), string(prev.Game.Status), prev.Game.Level)
		if err != nil {
			return fmt.Errorf("postgres: update round: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return service.ErrConflict
		}
		if next.Settled() {
			if _, err := tx.Exec(ctx, `
				DELETE FROM active_rounds WHERE player_id = $1 AND round_id = $2::uuid`,
				next.PlayerID, next.ID); err != nil {
				return fmt.Errorf("postgres: release active round: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return service.Record{}, err
	}
	return next, nil
}

type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func getRound(ctx context.Context, q querier, playerID, roundID string, createdAt time.Time) (service.Record, error) {
	row := q.QueryRow(ctx, selectRound+` WHERE id = $1::uuid AND created_at = $2 AND player_id = $3`,
		roundID, createdAt, playerID)
	return scanRound(row)
}

func scanRound(row pgx.Row) (service.Record, error) {
	var (
		rec                              service.Record
		difficulty, gameStatus, walletSt string
		betCents, payoutCents            int64
		level                            int16
		picks                            []int16
	)
	err := row.Scan(&rec.ID, &rec.CreatedAt, &rec.PlayerID, &rec.IdempotencyKey, &difficulty, &betCents,
		&rec.Game.ServerSeed, &rec.Game.ClientSeed, &level, &picks, &gameStatus, &payoutCents,
		&walletSt, &rec.Version, &rec.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return service.Record{}, service.ErrRoundNotFound
	}
	if err != nil {
		return service.Record{}, fmt.Errorf("postgres: scan round: %w", err)
	}
	rec.CreatedAt = rec.CreatedAt.UTC()
	rec.UpdatedAt = rec.UpdatedAt.UTC()
	rec.WalletStatus = service.WalletStatus(walletSt)
	rec.Game.Difficulty = game.Difficulty(difficulty)
	rec.Game.Bet = money.Money(betCents)
	rec.Game.Level = int(level)
	rec.Game.Picks = toInts(picks)
	rec.Game.Status = game.Status(gameStatus)
	rec.Game.Payout = money.Money(payoutCents)
	if err := rec.Validate(); err != nil {
		return service.Record{}, fmt.Errorf("postgres: round %s: %w", rec.ID, err)
	}
	return rec, nil
}

func toInt16s(in []int) []int16 {
	out := make([]int16, len(in))
	for i, v := range in {
		out[i] = int16(v)
	}
	return out
}

func toInts(in []int16) []int {
	out := make([]int, len(in))
	for i, v := range in {
		out[i] = int(v)
	}
	return out
}
