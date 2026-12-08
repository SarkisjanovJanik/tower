package service

import (
	"fmt"
	"slices"
	"time"

	"github.com/SarkisjanovJanik/tower/game"
)

type WalletStatus string

const (
	DebitPending  WalletStatus = "DEBIT_PENDING"
	Debited       WalletStatus = "DEBITED"
	DebitRejected WalletStatus = "DEBIT_REJECTED"
	CreditPending WalletStatus = "CREDIT_PENDING"
	Credited      WalletStatus = "CREDITED"
)

var walletTransitions = map[WalletStatus][]WalletStatus{
	DebitPending:  {Debited, DebitRejected},
	Debited:       {Debited, CreditPending},
	CreditPending: {Credited},
}

type Record struct {
	ID             string
	PlayerID       string
	IdempotencyKey string
	CreatedAt      time.Time
	UpdatedAt      time.Time
	WalletStatus   WalletStatus
	Version        int64
	Game           game.Round
}

func (r Record) Validate() error {
	if r.ID == "" || r.PlayerID == "" || r.IdempotencyKey == "" || r.CreatedAt.IsZero() || r.UpdatedAt.IsZero() {
		return fmt.Errorf("%w: missing identity or timestamps", ErrInvalidRecord)
	}
	if r.Version < 0 {
		return fmt.Errorf("%w: negative version", ErrInvalidRecord)
	}
	if err := r.Game.Validate(); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidRecord, err)
	}
	notStarted := r.Game.Status == game.Active && r.Game.Level == 0 && len(r.Game.Picks) == 0
	var ok bool
	switch r.WalletStatus {
	case DebitPending, DebitRejected:
		ok = notStarted
	case Debited:
		ok = r.Game.Status == game.Active || r.Game.Status == game.Lost
	case CreditPending, Credited:
		ok = r.Game.Status == game.CashedOut
	default:
		return fmt.Errorf("%w: unknown wallet status %q", ErrInvalidRecord, r.WalletStatus)
	}
	if !ok {
		return fmt.Errorf("%w: wallet status %s does not allow game state %s at level %d",
			ErrInvalidRecord, r.WalletStatus, r.Game.Status, r.Game.Level)
	}
	return nil
}

func (r Record) Settled() bool {
	switch r.WalletStatus {
	case DebitRejected, Credited:
		return true
	case Debited:
		return r.Game.Status == game.Lost
	default:
		return false
	}
}

func ValidateTransition(prev, next Record) error {
	if err := prev.Validate(); err != nil {
		return err
	}
	if err := next.Validate(); err != nil {
		return err
	}
	if next.ID != prev.ID || next.PlayerID != prev.PlayerID || next.IdempotencyKey != prev.IdempotencyKey ||
		!next.CreatedAt.Equal(prev.CreatedAt) {
		return fmt.Errorf("%w: identity changed", ErrInvalidTransition)
	}
	if !slices.Contains(walletTransitions[prev.WalletStatus], next.WalletStatus) {
		return fmt.Errorf("%w: wallet %s -> %s", ErrInvalidTransition, prev.WalletStatus, next.WalletStatus)
	}
	gameChanged := !sameRound(prev.Game, next.Game)
	if prev.WalletStatus == next.WalletStatus && !gameChanged {
		return fmt.Errorf("%w: nothing changed", ErrInvalidTransition)
	}
	if !gameChanged {
		return nil
	}
	if prev.WalletStatus != Debited {
		return fmt.Errorf("%w: game changed while wallet is %s", ErrInvalidTransition, prev.WalletStatus)
	}
	if !isOneAction(prev.Game, next.Game) {
		return fmt.Errorf("%w: game state is not reachable by one action", ErrInvalidTransition)
	}
	return nil
}

func isOneAction(prev, next game.Round) bool {
	var expected game.Round
	var err error
	switch len(next.Picks) {
	case len(prev.Picks) + 1:
		expected, err = prev.Pick(next.Picks[len(next.Picks)-1])
	case len(prev.Picks):
		expected, err = prev.CashOut()
	default:
		return false
	}
	return err == nil && sameRound(expected, next)
}

func sameRound(a, b game.Round) bool {
	return a.Difficulty == b.Difficulty && a.Bet == b.Bet && a.ServerSeed == b.ServerSeed &&
		a.ClientSeed == b.ClientSeed && a.Level == b.Level && slices.Equal(a.Picks, b.Picks) &&
		a.Status == b.Status && a.Payout == b.Payout
}
