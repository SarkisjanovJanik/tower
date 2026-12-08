package service

import (
	"slices"
	"time"

	"github.com/SarkisjanovJanik/tower/fair"
	"github.com/SarkisjanovJanik/tower/game"
	"github.com/SarkisjanovJanik/tower/money"
)

type RoundStatus string

const (
	StatusPending   RoundStatus = "PENDING"
	StatusActive    RoundStatus = "ACTIVE"
	StatusLost      RoundStatus = "LOST"
	StatusCashedOut RoundStatus = "CASHED_OUT"
)

type Round struct {
	ID             string
	PlayerID       string
	CreatedAt      time.Time
	Difficulty     string
	Bet            string
	ClientSeed     string
	ServerSeedHash string
	Status         RoundStatus
	Level          int
	Picks          []int
	Multiplier     string
	NextMultiplier string
	Payout         string
	PayoutPending  bool
	ServerSeed     string
	Traps          []int
}

func newRound(rec Record) (Round, error) {
	g := rec.Game
	r := Round{
		ID:             rec.ID,
		PlayerID:       rec.PlayerID,
		CreatedAt:      rec.CreatedAt,
		Difficulty:     string(g.Difficulty),
		Bet:            g.Bet.String(),
		ClientSeed:     g.ClientSeed,
		ServerSeedHash: fair.HashServerSeed(g.ServerSeed),
		Status:         publicStatus(rec),
		Level:          g.Level,
		Picks:          slices.Clone(g.Picks),
		Multiplier:     money.Money(0).String(),
		Payout:         g.Payout.String(),
		PayoutPending:  rec.WalletStatus == CreditPending,
	}
	if g.Level > 0 {
		m, err := g.CurrentMultiplier()
		if err != nil {
			return Round{}, err
		}
		r.Multiplier = m.String()
	}
	if r.Status == StatusPending || r.Status == StatusActive {
		next, err := game.MultiplierAt(g.Difficulty, g.Level+1)
		if err != nil {
			return Round{}, err
		}
		r.NextMultiplier = next.String()
		return r, nil
	}
	traps, err := g.Traps()
	if err != nil {
		return Round{}, err
	}
	r.ServerSeed = g.ServerSeed
	r.Traps = traps
	return r, nil
}

func publicStatus(rec Record) RoundStatus {
	switch rec.WalletStatus {
	case DebitPending:
		return StatusPending
	case CreditPending, Credited:
		return StatusCashedOut
	}
	if rec.Game.Status == game.Lost {
		return StatusLost
	}
	return StatusActive
}
