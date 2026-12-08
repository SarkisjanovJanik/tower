package service

import (
	"errors"
	"testing"
	"time"

	"github.com/SarkisjanovJanik/tower/game"
)

const (
	testServerSeed = "a3f1c2e4b5d6978812345678abcdef0123456789abcdef0123456789abcdef01"
	testClientSeed = "player-seed-1"
	easyTrap0      = 2
)

func gameStates(t *testing.T) map[string]game.Round {
	t.Helper()
	initial, err := game.NewRound(game.Easy, 100, testServerSeed, testClientSeed)
	if err != nil {
		t.Fatal(err)
	}
	climbed, err := initial.Pick(0)
	if err != nil {
		t.Fatal(err)
	}
	lost, err := initial.Pick(easyTrap0)
	if err != nil {
		t.Fatal(err)
	}
	cashed, err := climbed.CashOut()
	if err != nil {
		t.Fatal(err)
	}
	return map[string]game.Round{"initial": initial, "climbed": climbed, "lost": lost, "cashed": cashed}
}

func record(status WalletStatus, g game.Round) Record {
	now := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	return Record{
		ID: "r1", PlayerID: "p1", IdempotencyKey: "k1",
		CreatedAt: now, UpdatedAt: now, WalletStatus: status, Game: g,
	}
}

func TestRecordValidateWalletGameCombinations(t *testing.T) {
	allowed := map[WalletStatus][]string{
		DebitPending:  {"initial"},
		DebitRejected: {"initial"},
		Debited:       {"initial", "climbed", "lost"},
		CreditPending: {"cashed"},
		Credited:      {"cashed"},
	}
	states := gameStates(t)
	for status, okStates := range allowed {
		for name, g := range states {
			want := false
			for _, s := range okStates {
				want = want || s == name
			}
			err := record(status, g).Validate()
			if want && err != nil {
				t.Errorf("%s + %s: unexpected error %v", status, name, err)
			}
			if !want && !errors.Is(err, ErrInvalidRecord) {
				t.Errorf("%s + %s: err = %v, want ErrInvalidRecord", status, name, err)
			}
		}
	}
}

func TestRecordValidateRejectsBrokenFields(t *testing.T) {
	g := gameStates(t)["initial"]
	cases := map[string]func(r *Record){
		"unknown wallet status": func(r *Record) { r.WalletStatus = "PAID" },
		"empty id":              func(r *Record) { r.ID = "" },
		"empty player":          func(r *Record) { r.PlayerID = "" },
		"empty idempotency key": func(r *Record) { r.IdempotencyKey = "" },
		"zero created at":       func(r *Record) { r.CreatedAt = time.Time{} },
		"negative version":      func(r *Record) { r.Version = -1 },
		"invalid game":          func(r *Record) { r.Game.Level = -1 },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			r := record(DebitPending, g)
			mutate(&r)
			if err := r.Validate(); !errors.Is(err, ErrInvalidRecord) {
				t.Fatalf("err = %v, want ErrInvalidRecord", err)
			}
		})
	}
}

func TestSettled(t *testing.T) {
	states := gameStates(t)
	cases := []struct {
		status WalletStatus
		state  string
		want   bool
	}{
		{DebitPending, "initial", false},
		{DebitRejected, "initial", true},
		{Debited, "climbed", false},
		{Debited, "lost", true},
		{CreditPending, "cashed", false},
		{Credited, "cashed", true},
	}
	for _, c := range cases {
		if got := record(c.status, states[c.state]).Settled(); got != c.want {
			t.Errorf("%s + %s: Settled() = %v, want %v", c.status, c.state, got, c.want)
		}
	}
}

func TestValidateTransition(t *testing.T) {
	s := gameStates(t)
	advanced, err := s["climbed"].Pick(0)
	if err != nil {
		t.Fatal(err)
	}
	cashedAfterTwo, err := advanced.CashOut()
	if err != nil {
		t.Fatal(err)
	}
	r := func(status WalletStatus, g game.Round) Record { return record(status, g) }

	valid := []struct {
		name       string
		prev, next Record
	}{
		{"debit confirmed", r(DebitPending, s["initial"]), r(Debited, s["initial"])},
		{"debit rejected", r(DebitPending, s["initial"]), r(DebitRejected, s["initial"])},
		{"safe pick", r(Debited, s["initial"]), r(Debited, s["climbed"])},
		{"trap pick", r(Debited, s["initial"]), r(Debited, s["lost"])},
		{"cash out records payout intent", r(Debited, s["climbed"]), r(CreditPending, s["cashed"])},
		{"credit confirmed", r(CreditPending, s["cashed"]), r(Credited, s["cashed"])},
	}
	for _, c := range valid {
		t.Run("valid/"+c.name, func(t *testing.T) {
			if err := ValidateTransition(c.prev, c.next); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}

	changedBet := s["climbed"]
	changedBet.Bet = 200
	changedPlayer := r(Debited, s["climbed"])
	changedPlayer.PlayerID = "p2"
	invalid := []struct {
		name       string
		prev, next Record
	}{
		{"lost back to active", r(Debited, s["lost"]), r(Debited, s["initial"])},
		{"credited back to pending", r(Credited, s["cashed"]), r(CreditPending, s["cashed"])},
		{"debited back to debit pending", r(Debited, s["initial"]), r(DebitPending, s["initial"])},
		{"rejected round starts playing", r(DebitRejected, s["initial"]), r(Debited, s["climbed"])},
		{"play before debit confirmed", r(DebitPending, s["initial"]), r(Debited, s["climbed"])},
		{"two actions at once", r(Debited, s["initial"]), r(Debited, advanced)},
		{"pick and cash out at once", r(Debited, s["initial"]), r(CreditPending, s["cashed"])},
		{"cash out from wrong level", r(Debited, s["climbed"]), r(CreditPending, cashedAfterTwo)},
		{"game changes after payout requested", r(CreditPending, s["cashed"]), r(Credited, cashedAfterTwo)},
		{"bet changed", r(Debited, s["initial"]), r(Debited, changedBet)},
		{"player changed", r(Debited, s["initial"]), changedPlayer},
		{"nothing changed", r(Debited, s["climbed"]), r(Debited, s["climbed"])},
	}
	for _, c := range invalid {
		t.Run("invalid/"+c.name, func(t *testing.T) {
			err := ValidateTransition(c.prev, c.next)
			if !errors.Is(err, ErrInvalidTransition) && !errors.Is(err, ErrInvalidRecord) {
				t.Fatalf("err = %v, want ErrInvalidTransition or ErrInvalidRecord", err)
			}
		})
	}
}
