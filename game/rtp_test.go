package game

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"strings"
	"testing"

	"github.com/SarkisjanovJanik/tower/fair"
	"github.com/SarkisjanovJanik/tower/money"
)

func TestExactRTPKnownValues(t *testing.T) {
	cases := []struct {
		d     Difficulty
		level int
		bet   money.Money
		want  *big.Rat
	}{
		{Easy, 1, 100, big.NewRat(9675, 10000)},
		{Easy, 1, 10, big.NewRat(90, 100)},
		{Hard, 1, 100, big.NewRat(97, 100)},
		{Hard, 10, 100, big.NewRat(97, 100)},
		{Medium, 1, 100, big.NewRat(2*145, 3*100)},
	}
	for _, c := range cases {
		got, err := ExactRTP(c.d, c.level, c.bet)
		if err != nil {
			t.Fatal(err)
		}
		if got.Cmp(c.want) != 0 {
			t.Fatalf("%s k=%d bet=%s: RTP = %s, want %s", c.d, c.level, c.bet, got.FloatString(6), c.want.FloatString(6))
		}
	}
}

func TestExactRTPNeverExceeds97(t *testing.T) {
	limit := big.NewRat(97, 100)
	for _, d := range []Difficulty{Easy, Medium, Hard} {
		for k := 1; k <= Levels; k++ {
			for _, bet := range []money.Money{money.MinBet, 100, 1250, money.MaxBet} {
				rtp, err := ExactRTP(d, k, bet)
				if err != nil {
					t.Fatal(err)
				}
				if rtp.Cmp(limit) > 0 {
					t.Fatalf("%s k=%d bet=%s: RTP %s above 97%%", d, k, bet, rtp.FloatString(6))
				}
			}
		}
	}
}

func TestExactRTPRejectsInvalidInput(t *testing.T) {
	if _, err := ExactRTP(Easy, 0, 100); !errors.Is(err, ErrInvalidLevel) {
		t.Fatalf("err = %v, want ErrInvalidLevel", err)
	}
	if _, err := ExactRTP(Easy, 1, 0); !errors.Is(err, money.ErrBetOutOfRange) {
		t.Fatalf("err = %v, want ErrBetOutOfRange", err)
	}
}

func TestExactRTPTable(t *testing.T) {
	var b strings.Builder
	fmt.Fprintf(&b, "\nbet 1.00, percentages rounded to 4 decimals, exact fraction in parentheses\n")
	fmt.Fprintf(&b, "| k | EASY | MEDIUM | HARD |\n|---|---|---|---|\n")
	for k := 1; k <= Levels; k++ {
		fmt.Fprintf(&b, "| %d |", k)
		for _, d := range []Difficulty{Easy, Medium, Hard} {
			rtp, err := ExactRTP(d, k, 100)
			if err != nil {
				t.Fatal(err)
			}
			pct := new(big.Rat).Mul(rtp, big.NewRat(100, 1))
			fmt.Fprintf(&b, " %s%% (%s) |", pct.FloatString(4), rtp.RatString())
		}
		b.WriteString("\n")
	}
	t.Log(b.String())
}

const (
	monteCarloSigmas    = 5
	monteCarloTolerance = 0.02
)

func playStrategy(t *testing.T, d Difficulty, cashOutLevel, rounds int) (paid, staked int64) {
	t.Helper()
	const bet = money.Money(100)
	for i := 0; i < rounds; i++ {
		seed := fair.HashServerSeed(fmt.Sprintf("monte-carlo:%s:%d:%d", d, cashOutLevel, i))
		r, err := NewRound(d, bet, seed, "monte-carlo")
		if err != nil {
			t.Fatal(err)
		}
		for r.Status == Active && r.Level < cashOutLevel {
			if r, err = r.Pick(0); err != nil {
				t.Fatal(err)
			}
		}
		if r.Status == Active {
			if r, err = r.CashOut(); err != nil {
				t.Fatal(err)
			}
		}
		paid += int64(r.Payout)
		staked += int64(bet)
	}
	return paid, staked
}

func TestMonteCarloRTPMatchesExact(t *testing.T) {
	cases := []struct {
		d     Difficulty
		level int
	}{
		{Easy, 1},
		{Easy, 2},
		{Medium, 1},
		{Hard, 1},
	}
	for _, c := range cases {
		t.Run(fmt.Sprintf("%s_k%d", c.d, c.level), func(t *testing.T) {
			t.Parallel()
			exactRat, err := ExactRTP(c.d, c.level, 100)
			if err != nil {
				t.Fatal(err)
			}
			exact, _ := exactRat.Float64()

			n := float64(c.d.Tiles())
			q := math.Pow((n-1)/n, float64(c.level))
			m, err := MultiplierAt(c.d, c.level)
			if err != nil {
				t.Fatal(err)
			}
			stdDev := float64(m) / 100 * math.Sqrt(q*(1-q))
			rounds := int(math.Ceil(math.Pow(monteCarloSigmas*stdDev/monteCarloTolerance, 2)))

			paid, staked := playStrategy(t, c.d, c.level, rounds)
			observed := float64(paid) / float64(staked)
			t.Logf("rounds=%d exact=%.4f observed=%.4f diff=%+.4f tolerance=%.4f",
				rounds, exact, observed, observed-exact, monteCarloTolerance)
			if math.Abs(observed-exact) > monteCarloTolerance {
				t.Fatalf("observed RTP %.4f differs from exact %.4f by more than %.4f (%d sigma)",
					observed, exact, monteCarloTolerance, monteCarloSigmas)
			}
		})
	}
}
