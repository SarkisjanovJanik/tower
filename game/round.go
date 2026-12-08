package game

import (
	"errors"
	"fmt"
	"slices"

	"github.com/SarkisjanovJanik/tower/fair"
	"github.com/SarkisjanovJanik/tower/money"
)

type Status string

const (
	Active    Status = "ACTIVE"
	Lost      Status = "LOST"
	CashedOut Status = "CASHED_OUT"
)

var (
	ErrRoundNotActive   = errors.New("game: round is not active")
	ErrInvalidTile      = errors.New("game: tile out of range")
	ErrNothingToCashOut = errors.New("game: cash out requires at least one safe level")
	ErrInvalidRound     = errors.New("game: invalid round state")
)

type Round struct {
	Difficulty Difficulty
	Bet        money.Money
	ServerSeed string
	ClientSeed string
	Level      int
	Picks      []int
	Status     Status
	Payout     money.Money
}

func NewRound(d Difficulty, bet money.Money, serverSeed, clientSeed string) (Round, error) {
	if d.Tiles() == 0 {
		return Round{}, ErrInvalidDifficulty
	}
	if err := money.ValidateBet(bet); err != nil {
		return Round{}, err
	}
	if err := fair.ValidateServerSeed(serverSeed); err != nil {
		return Round{}, err
	}
	if err := fair.ValidateClientSeed(clientSeed); err != nil {
		return Round{}, err
	}
	return Round{
		Difficulty: d,
		Bet:        bet,
		ServerSeed: serverSeed,
		ClientSeed: clientSeed,
		Status:     Active,
	}, nil
}

func (r Round) Validate() error {
	if _, err := NewRound(r.Difficulty, r.Bet, r.ServerSeed, r.ClientSeed); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidRound, err)
	}
	if r.Level < 0 || r.Level > Levels {
		return fmt.Errorf("%w: level %d out of [0, %d]", ErrInvalidRound, r.Level, Levels)
	}
	tiles := r.Difficulty.Tiles()
	for _, tile := range r.Picks {
		if tile < 0 || tile >= tiles {
			return fmt.Errorf("%w: pick %d out of range", ErrInvalidRound, tile)
		}
	}
	switch r.Status {
	case Active:
		if r.Level == Levels || len(r.Picks) != r.Level || r.Payout != 0 {
			return fmt.Errorf("%w: inconsistent active round", ErrInvalidRound)
		}
	case Lost:
		if r.Level == Levels || len(r.Picks) != r.Level+1 || r.Payout != 0 {
			return fmt.Errorf("%w: inconsistent lost round", ErrInvalidRound)
		}
	case CashedOut:
		if r.Level < 1 || len(r.Picks) != r.Level {
			return fmt.Errorf("%w: inconsistent cashed out round", ErrInvalidRound)
		}
		want, err := r.payoutAt(r.Level)
		if err != nil || r.Payout != want {
			return fmt.Errorf("%w: payout %s does not match level %d", ErrInvalidRound, r.Payout, r.Level)
		}
	default:
		return fmt.Errorf("%w: unknown status %q", ErrInvalidRound, r.Status)
	}
	return r.validateHistory()
}

func (r Round) validateHistory() error {
	traps, err := r.Traps()
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidRound, err)
	}
	for level := 0; level < r.Level; level++ {
		if r.Picks[level] == traps[level] {
			return fmt.Errorf("%w: pick at level %d is a trap but the round continued", ErrInvalidRound, level)
		}
	}
	if r.Status == Lost && r.Picks[r.Level] != traps[r.Level] {
		return fmt.Errorf("%w: lost round's last pick is not a trap", ErrInvalidRound)
	}
	return nil
}

func (r Round) Traps() ([]int, error) {
	return fair.TrapPositions(r.ServerSeed, r.ClientSeed, r.Difficulty.Tiles(), Levels)
}

func (r Round) Pick(tile int) (Round, error) {
	if err := r.Validate(); err != nil {
		return r, err
	}
	if r.Status != Active {
		return r, ErrRoundNotActive
	}
	if tile < 0 || tile >= r.Difficulty.Tiles() {
		return r, ErrInvalidTile
	}
	traps, err := r.Traps()
	if err != nil {
		return r, fmt.Errorf("game: compute traps: %w", err)
	}

	next := r
	next.Picks = append(slices.Clone(r.Picks), tile)
	if tile == traps[r.Level] {
		next.Status = Lost
		next.Payout = 0
		return next, nil
	}
	next.Level++
	if next.Level == Levels {
		return next.cashOut()
	}
	return next, nil
}

func (r Round) CashOut() (Round, error) {
	if err := r.Validate(); err != nil {
		return r, err
	}
	if r.Status != Active {
		return r, ErrRoundNotActive
	}
	if r.Level < 1 {
		return r, ErrNothingToCashOut
	}
	return r.cashOut()
}

func (r Round) CurrentMultiplier() (Multiplier, error) {
	return MultiplierAt(r.Difficulty, r.Level)
}

func (r Round) cashOut() (Round, error) {
	payout, err := r.payoutAt(r.Level)
	if err != nil {
		return r, err
	}
	next := r
	next.Picks = slices.Clone(r.Picks)
	next.Status = CashedOut
	next.Payout = payout
	return next, nil
}

func (r Round) payoutAt(level int) (money.Money, error) {
	m, err := MultiplierAt(r.Difficulty, level)
	if err != nil {
		return 0, err
	}
	payout, err := r.Bet.MulHundredths(int64(m))
	if err != nil {
		return 0, fmt.Errorf("game: compute payout: %w", err)
	}
	return payout, nil
}
