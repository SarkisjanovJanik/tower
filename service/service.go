package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/SarkisjanovJanik/tower/fair"
	"github.com/SarkisjanovJanik/tower/game"
	"github.com/SarkisjanovJanik/tower/money"
	"github.com/SarkisjanovJanik/tower/wallet"
)

var (
	ErrInvalidRequest      = errors.New("service: player id and idempotency key are required")
	ErrIdempotencyMismatch = errors.New("service: idempotency key reused with different parameters")
	ErrInsufficientFunds   = wallet.ErrInsufficientFunds
	ErrWalletUnavailable   = errors.New("service: wallet did not confirm the operation, retry the request")
	ErrRoundNotActive      = errors.New("service: round is not active")
)

type Options struct {
	Now           func() time.Time
	NewID         func() string
	NewServerSeed func() (string, error)
}

type Service struct {
	repo          Repository
	wallet        wallet.Wallet
	now           func() time.Time
	newID         func() string
	newServerSeed func() (string, error)
}

func New(repo Repository, w wallet.Wallet, opts Options) *Service {
	s := &Service{
		repo:          repo,
		wallet:        w,
		now:           opts.Now,
		newID:         opts.NewID,
		newServerSeed: opts.NewServerSeed,
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.newID == nil {
		s.newID = uuid.NewString
	}
	if s.newServerSeed == nil {
		s.newServerSeed = fair.NewServerSeed
	}
	return s
}

func (s *Service) StartRound(ctx context.Context, playerID, idempotencyKey, bet, difficulty, clientSeed string) (Round, error) {
	if playerID == "" || idempotencyKey == "" {
		return Round{}, ErrInvalidRequest
	}
	amount, err := money.Parse(bet)
	if err != nil {
		return Round{}, err
	}
	d, err := game.ParseDifficulty(difficulty)
	if err != nil {
		return Round{}, err
	}
	serverSeed, err := s.newServerSeed()
	if err != nil {
		return Round{}, err
	}
	g, err := game.NewRound(d, amount, serverSeed, clientSeed)
	if err != nil {
		return Round{}, err
	}
	now := s.timestamp()
	rec, created, err := s.repo.CreateRound(ctx, Record{
		ID:             s.newID(),
		PlayerID:       playerID,
		IdempotencyKey: idempotencyKey,
		CreatedAt:      now,
		UpdatedAt:      now,
		WalletStatus:   DebitPending,
		Game:           g,
	})
	if err != nil {
		return Round{}, err
	}
	if !created && (rec.Game.Bet != amount || rec.Game.Difficulty != d || rec.Game.ClientSeed != clientSeed) {
		return Round{}, ErrIdempotencyMismatch
	}
	settled, err := s.settleDebit(ctx, rec)
	if errors.Is(err, ErrConflict) {
		if settled, err = s.repo.GetRound(ctx, rec.PlayerID, rec.ID); err == nil {
			settled, err = s.settleDebit(ctx, settled)
		}
	}
	if err != nil {
		return Round{}, err
	}
	return newRound(settled)
}

func (s *Service) Pick(ctx context.Context, playerID, roundID string, tile int) (Round, error) {
	rec, err := s.repo.GetRound(ctx, playerID, roundID)
	if err != nil {
		return Round{}, err
	}
	if rec, err = s.ensurePlayable(ctx, rec); err != nil {
		return Round{}, err
	}
	g, err := rec.Game.Pick(tile)
	if err != nil {
		return Round{}, err
	}
	return s.applyAction(ctx, rec, g)
}

func (s *Service) CashOut(ctx context.Context, playerID, roundID string) (Round, error) {
	rec, err := s.repo.GetRound(ctx, playerID, roundID)
	if err != nil {
		return Round{}, err
	}
	switch rec.WalletStatus {
	case CreditPending:
		if rec, err = s.settleCredit(ctx, rec); err != nil {
			return Round{}, err
		}
		return newRound(rec)
	case Credited:
		return newRound(rec)
	}
	if rec, err = s.ensurePlayable(ctx, rec); err != nil {
		return Round{}, err
	}
	g, err := rec.Game.CashOut()
	if err != nil {
		return Round{}, err
	}
	return s.applyAction(ctx, rec, g)
}

func (s *Service) ensurePlayable(ctx context.Context, rec Record) (Record, error) {
	rec, err := s.settleDebit(ctx, rec)
	if err != nil {
		return Record{}, err
	}
	if rec.WalletStatus != Debited || rec.Game.Status != game.Active {
		return Record{}, ErrRoundNotActive
	}
	return rec, nil
}

func (s *Service) applyAction(ctx context.Context, prev Record, g game.Round) (Round, error) {
	next := prev
	next.Game = g
	next.UpdatedAt = s.timestamp()
	if g.Status == game.CashedOut {
		next.WalletStatus = CreditPending
	}
	rec, err := s.repo.UpdateRound(ctx, prev, next)
	if err != nil {
		return Round{}, err
	}
	if rec.WalletStatus == CreditPending {
		if rec, err = s.settleCredit(ctx, rec); err != nil {
			return Round{}, err
		}
	}
	return newRound(rec)
}

func (s *Service) settleDebit(ctx context.Context, rec Record) (Record, error) {
	switch rec.WalletStatus {
	case DebitRejected:
		return Record{}, ErrInsufficientFunds
	case DebitPending:
	default:
		return rec, nil
	}
	err := s.wallet.Debit(ctx, debitTxID(rec.ID), rec.PlayerID, rec.Game.Bet)
	switch {
	case errors.Is(err, wallet.ErrInsufficientFunds):
		if _, err := s.settle(ctx, rec, DebitRejected); err != nil {
			return Record{}, err
		}
		return Record{}, ErrInsufficientFunds
	case err != nil:
		return Record{}, fmt.Errorf("%w: debit: %w", ErrWalletUnavailable, err)
	}
	return s.settle(ctx, rec, Debited)
}

func (s *Service) settleCredit(ctx context.Context, rec Record) (Record, error) {
	if rec.WalletStatus != CreditPending {
		return rec, nil
	}
	if err := s.wallet.Credit(ctx, creditTxID(rec.ID), rec.PlayerID, rec.Game.Payout); err != nil {
		return Record{}, fmt.Errorf("%w: credit: %w", ErrWalletUnavailable, err)
	}
	return s.settle(ctx, rec, Credited)
}

func (s *Service) settle(ctx context.Context, prev Record, status WalletStatus) (Record, error) {
	next := prev
	next.WalletStatus = status
	next.UpdatedAt = s.timestamp()
	rec, err := s.repo.UpdateRound(ctx, prev, next)
	if !errors.Is(err, ErrConflict) {
		return rec, err
	}
	current, err := s.repo.GetRound(ctx, prev.PlayerID, prev.ID)
	if err != nil {
		return Record{}, err
	}
	if current.WalletStatus != status || !sameRound(current.Game, prev.Game) {
		return Record{}, ErrConflict
	}
	return current, nil
}

func (s *Service) timestamp() time.Time {
	return s.now().UTC().Truncate(time.Microsecond)
}

func debitTxID(roundID string) string {
	return "bet:" + roundID
}

func creditTxID(roundID string) string {
	return "win:" + roundID
}
