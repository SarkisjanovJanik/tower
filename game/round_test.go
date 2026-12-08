package game

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/SarkisjanovJanik/tower/fair"
	"github.com/SarkisjanovJanik/tower/money"
)

const (
	vectorServerSeed = "a3f1c2e4b5d6978812345678abcdef0123456789abcdef0123456789abcdef01"
	vectorClientSeed = "player-seed-1"
)

var (
	easyTraps   = []int{2, 1, 1, 3, 2, 1, 0, 0, 2, 1}
	hardTraps   = []int{0, 1, 1, 1, 0, 1, 0, 0, 0, 1}
	mediumTraps = []int{0, 2, 1, 1, 0, 2, 2, 1, 2, 1}
)

const (
	mediumServerSeed = "0000000000000000000000000000000000000000000000000000000000000000"
	mediumClientSeed = "x"
)

func safeTile(trap int) int {
	if trap == 0 {
		return 1
	}
	return 0
}

func newEasyRound(t *testing.T, bet money.Money) Round {
	t.Helper()
	r, err := NewRound(Easy, bet, vectorServerSeed, vectorClientSeed)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func mustPick(t *testing.T, r Round, tile int) Round {
	t.Helper()
	next, err := r.Pick(tile)
	if err != nil {
		t.Fatalf("Pick(%d) at level %d: %v", tile, r.Level, err)
	}
	return next
}

func TestNewRoundValidates(t *testing.T) {
	good := strings.Repeat("0", 64)
	cases := []struct {
		name       string
		d          Difficulty
		bet        money.Money
		serverSeed string
		clientSeed string
		want       error
	}{
		{"bad difficulty", "EXPERT", 100, good, "x", ErrInvalidDifficulty},
		{"bet too small", Easy, 9, good, "x", money.ErrBetOutOfRange},
		{"bet too large", Easy, 100001, good, "x", money.ErrBetOutOfRange},
		{"bad server seed", Easy, 100, "abc", "x", fair.ErrInvalidServerSeed},
		{"bad client seed", Easy, 100, good, "a b", fair.ErrInvalidClientSeed},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := NewRound(c.d, c.bet, c.serverSeed, c.clientSeed); !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
		})
	}
}

func TestNewRoundIsActiveAtLevelZero(t *testing.T) {
	r := newEasyRound(t, 100)
	if r.Status != Active || r.Level != 0 || len(r.Picks) != 0 || r.Payout != 0 {
		t.Fatalf("unexpected initial round: %+v", r)
	}
}

func TestPickTrapLoses(t *testing.T) {
	r := mustPick(t, newEasyRound(t, 100), easyTraps[0])
	if r.Status != Lost || r.Level != 0 || r.Payout != 0 {
		t.Fatalf("unexpected round after trap: %+v", r)
	}
	if !slices.Equal(r.Picks, []int{easyTraps[0]}) {
		t.Fatalf("picks = %v", r.Picks)
	}
}

func TestPickSafeClimbs(t *testing.T) {
	r := mustPick(t, newEasyRound(t, 100), safeTile(easyTraps[0]))
	if r.Status != Active || r.Level != 1 || r.Payout != 0 {
		t.Fatalf("unexpected round after safe pick: %+v", r)
	}
}

func TestCashOutPayout(t *testing.T) {
	cases := []struct {
		name       string
		bet        string
		safeLevels int
		multiplier string
		payout     string
	}{
		{"bet 12.50, 3 levels", "12.50", 3, "2.29", "28.62"},
		{"bet 0.10, 1 level floors payout", "0.10", 1, "1.29", "0.12"},
		{"bet 1.00, 1 level", "1.00", 1, "1.29", "1.29"},
		{"max bet, 9 levels", "1000.00", 9, "12.91", "12910.00"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bet, err := money.Parse(c.bet)
			if err != nil {
				t.Fatal(err)
			}
			r := newEasyRound(t, bet)
			for level := 0; level < c.safeLevels; level++ {
				r = mustPick(t, r, safeTile(easyTraps[level]))
			}
			m, err := r.CurrentMultiplier()
			if err != nil {
				t.Fatal(err)
			}
			if m.String() != c.multiplier {
				t.Fatalf("multiplier = %s, want %s", m, c.multiplier)
			}
			r, err = r.CashOut()
			if err != nil {
				t.Fatal(err)
			}
			if r.Status != CashedOut || r.Level != c.safeLevels || r.Payout.String() != c.payout {
				t.Fatalf("got status=%s level=%d payout=%s, want CASHED_OUT %d %s",
					r.Status, r.Level, r.Payout, c.safeLevels, c.payout)
			}
		})
	}
}

func TestClearingLastLevelCashesOutAutomatically(t *testing.T) {
	r := newEasyRound(t, 100)
	for level := 0; level < Levels; level++ {
		r = mustPick(t, r, safeTile(easyTraps[level]))
	}
	if r.Status != CashedOut || r.Level != Levels || r.Payout.String() != "17.22" {
		t.Fatalf("got status=%s level=%d payout=%s, want CASHED_OUT 10 17.22", r.Status, r.Level, r.Payout)
	}
	if _, err := r.Pick(0); !errors.Is(err, ErrRoundNotActive) {
		t.Fatalf("pick after auto cash out: err = %v, want ErrRoundNotActive", err)
	}
}

func TestCashOutRequiresSafeLevel(t *testing.T) {
	if _, err := newEasyRound(t, 100).CashOut(); !errors.Is(err, ErrNothingToCashOut) {
		t.Fatalf("err = %v, want ErrNothingToCashOut", err)
	}
}

func TestNoActionsAfterRoundEnds(t *testing.T) {
	lost := mustPick(t, newEasyRound(t, 100), easyTraps[0])
	cashed, err := mustPick(t, newEasyRound(t, 100), safeTile(easyTraps[0])).CashOut()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []Round{lost, cashed} {
		if _, err := r.Pick(0); !errors.Is(err, ErrRoundNotActive) {
			t.Fatalf("%s: Pick err = %v, want ErrRoundNotActive", r.Status, err)
		}
		if _, err := r.CashOut(); !errors.Is(err, ErrRoundNotActive) {
			t.Fatalf("%s: CashOut err = %v, want ErrRoundNotActive", r.Status, err)
		}
	}
}

func TestPickRejectsInvalidTile(t *testing.T) {
	r := newEasyRound(t, 100)
	for _, tile := range []int{-1, 4} {
		if _, err := r.Pick(tile); !errors.Is(err, ErrInvalidTile) {
			t.Fatalf("Pick(%d) err = %v, want ErrInvalidTile", tile, err)
		}
	}
}

func TestTransitionsDoNotMutateOriginal(t *testing.T) {
	r1 := mustPick(t, newEasyRound(t, 100), safeTile(easyTraps[0]))
	r1.Picks = slices.Grow(r1.Picks, 10)

	a := mustPick(t, r1, safeTile(easyTraps[1]))
	b := mustPick(t, r1, easyTraps[1])

	if r1.Level != 1 || r1.Status != Active || len(r1.Picks) != 1 {
		t.Fatalf("original changed: %+v", r1)
	}
	if a.Picks[1] != safeTile(easyTraps[1]) || b.Picks[1] != easyTraps[1] {
		t.Fatalf("picks share memory: a=%v b=%v", a.Picks, b.Picks)
	}
}

func TestTrapsMatchFairVector(t *testing.T) {
	traps, err := newEasyRound(t, 100).Traps()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(traps, easyTraps) {
		t.Fatalf("traps = %v, want %v", traps, easyTraps)
	}
}

func TestValidateAcceptsStatesFromTransitions(t *testing.T) {
	active := mustPick(t, newEasyRound(t, 100), safeTile(easyTraps[0]))
	lost := mustPick(t, active, easyTraps[1])
	cashed, err := active.CashOut()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []Round{newEasyRound(t, 100), active, lost, cashed} {
		if err := r.Validate(); err != nil {
			t.Fatalf("%+v: %v", r, err)
		}
	}
}

func TestCorruptedRoundIsRejectedWithoutPanic(t *testing.T) {
	base := mustPick(t, newEasyRound(t, 100), safeTile(easyTraps[0]))
	cases := []struct {
		name   string
		mutate func(r *Round)
	}{
		{"negative level", func(r *Round) { r.Level = -1; r.Picks = nil }},
		{"active at top level", func(r *Round) { r.Level = Levels; r.Picks = make([]int, Levels) }},
		{"level above max", func(r *Round) { r.Level = Levels + 1 }},
		{"picks do not match level", func(r *Round) { r.Picks = nil }},
		{"pick out of range", func(r *Round) { r.Picks = []int{7} }},
		{"active with payout", func(r *Round) { r.Payout = 100 }},
		{"unknown status", func(r *Round) { r.Status = "PAUSED" }},
		{"bad difficulty", func(r *Round) { r.Difficulty = "EXPERT" }},
		{"bad bet", func(r *Round) { r.Bet = 0 }},
		{"bad server seed", func(r *Round) { r.ServerSeed = "" }},
		{"cashed out with wrong payout", func(r *Round) { r.Status = CashedOut; r.Payout = 999 }},
		{"cashed out at level zero", func(r *Round) { r.Status = CashedOut; r.Level = 0; r.Picks = nil }},
		{"lost with payout", func(r *Round) { r.Status = Lost; r.Picks = []int{0, 1}; r.Payout = 1 }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := base
			r.Picks = slices.Clone(base.Picks)
			c.mutate(&r)
			if err := r.Validate(); !errors.Is(err, ErrInvalidRound) {
				t.Fatalf("Validate err = %v, want ErrInvalidRound", err)
			}
			if _, err := r.Pick(0); !errors.Is(err, ErrInvalidRound) {
				t.Fatalf("Pick err = %v, want ErrInvalidRound", err)
			}
			if _, err := r.CashOut(); !errors.Is(err, ErrInvalidRound) {
				t.Fatalf("CashOut err = %v, want ErrInvalidRound", err)
			}
		})
	}
}

func TestHardFirstSafeLevelCashOut(t *testing.T) {
	r, err := NewRound(Hard, 100, vectorServerSeed, vectorClientSeed)
	if err != nil {
		t.Fatal(err)
	}
	r = mustPick(t, r, safeTile(hardTraps[0]))
	r, err = r.CashOut()
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != CashedOut || r.Level != 1 || r.Payout.String() != "1.94" {
		t.Fatalf("got status=%s level=%d payout=%s, want CASHED_OUT 1 1.94", r.Status, r.Level, r.Payout)
	}
}

func TestMediumTileRange(t *testing.T) {
	r, err := NewRound(Medium, 100, mediumServerSeed, mediumClientSeed)
	if err != nil {
		t.Fatal(err)
	}
	for tile := 0; tile <= 2; tile++ {
		if _, err := r.Pick(tile); err != nil {
			t.Fatalf("Pick(%d) on MEDIUM: %v", tile, err)
		}
	}
	if _, err := r.Pick(3); !errors.Is(err, ErrInvalidTile) {
		t.Fatalf("Pick(3) on MEDIUM: err = %v, want ErrInvalidTile", err)
	}
	if lost := mustPick(t, r, mediumTraps[0]); lost.Status != Lost {
		t.Fatalf("MEDIUM trap at level 0: status = %s, want LOST", lost.Status)
	}
}

func TestLoseAfterSeveralSafeLevels(t *testing.T) {
	r := newEasyRound(t, 100)
	for level := 0; level < 4; level++ {
		r = mustPick(t, r, safeTile(easyTraps[level]))
	}
	r = mustPick(t, r, easyTraps[4])
	if r.Status != Lost || r.Level != 4 || len(r.Picks) != 5 || r.Payout != 0 {
		t.Fatalf("got status=%s level=%d picks=%v payout=%s, want LOST 4 5-picks 0.00",
			r.Status, r.Level, r.Picks, r.Payout)
	}
}

func TestTrapOnLastLevelLosesInsteadOfAutoCashOut(t *testing.T) {
	r := newEasyRound(t, 100)
	for level := 0; level < Levels-1; level++ {
		r = mustPick(t, r, safeTile(easyTraps[level]))
	}
	r = mustPick(t, r, easyTraps[Levels-1])
	if r.Status != Lost || r.Level != Levels-1 || len(r.Picks) != Levels || r.Payout != 0 {
		t.Fatalf("got status=%s level=%d picks=%d payout=%s, want LOST 9 10-picks 0.00",
			r.Status, r.Level, len(r.Picks), r.Payout)
	}
	if err := r.Validate(); err != nil {
		t.Fatalf("lost on last level must be a valid state: %v", err)
	}
}

func TestValidateRejectsHistoryThatContradictsTraps(t *testing.T) {
	cases := []struct {
		name   string
		status Status
		level  int
		picks  []int
	}{
		{"active after stepping on a trap", Active, 1, []int{easyTraps[0]}},
		{"trap hidden in the middle", Active, 3, []int{safeTile(easyTraps[0]), easyTraps[1], safeTile(easyTraps[2])}},
		{"lost on a safe tile", Lost, 0, []int{safeTile(easyTraps[0])}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newEasyRound(t, 100)
			r.Status, r.Level, r.Picks = c.status, c.level, c.picks
			if err := r.Validate(); !errors.Is(err, ErrInvalidRound) {
				t.Fatalf("Validate err = %v, want ErrInvalidRound", err)
			}
			if _, err := r.CashOut(); !errors.Is(err, ErrInvalidRound) {
				t.Fatalf("CashOut err = %v, want ErrInvalidRound", err)
			}
		})
	}

	forged := newEasyRound(t, 100)
	forged.Status, forged.Level, forged.Picks = CashedOut, 1, []int{easyTraps[0]}
	forged.Payout = 129
	if err := forged.Validate(); !errors.Is(err, ErrInvalidRound) {
		t.Fatalf("cashed out through a trap: err = %v, want ErrInvalidRound", err)
	}
}
