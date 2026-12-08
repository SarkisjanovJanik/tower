package game

import (
	"errors"
	"math/big"
	"testing"
)

func TestMultiplierKnownValues(t *testing.T) {
	cases := []struct {
		d     Difficulty
		level int
		want  string
	}{
		{Hard, 1, "1.94"},
		{Medium, 1, "1.45"},
		{Easy, 1, "1.29"},
		{Hard, 10, "993.28"},
		{Easy, 10, "17.22"},
		{Medium, 10, "55.93"},
	}
	for _, c := range cases {
		m, err := MultiplierAt(c.d, c.level)
		if err != nil {
			t.Fatal(err)
		}
		if m.String() != c.want {
			t.Fatalf("%s k=%d: got %s, want %s", c.d, c.level, m, c.want)
		}
	}
}

func TestMultiplierMatchesExactFormula(t *testing.T) {
	for _, d := range []Difficulty{Easy, Medium, Hard} {
		n := int64(d.Tiles())
		p := big.NewRat(n-1, n)
		pk := big.NewRat(1, 1)
		for k := 1; k <= Levels; k++ {
			pk.Mul(pk, p)
			exact := new(big.Rat).Quo(big.NewRat(97, 100), pk)
			exact.Mul(exact, big.NewRat(100, 1))
			want := new(big.Int).Quo(exact.Num(), exact.Denom()).Int64()

			got, err := MultiplierAt(d, k)
			if err != nil {
				t.Fatal(err)
			}
			if int64(got) != want {
				t.Fatalf("%s k=%d: got %d hundredths, want %d", d, k, got, want)
			}
		}
	}
}

func TestMultiplierIncreasesWithLevel(t *testing.T) {
	for _, d := range []Difficulty{Easy, Medium, Hard} {
		prev := Multiplier(0)
		for k := 1; k <= Levels; k++ {
			m, _ := MultiplierAt(d, k)
			if m <= prev {
				t.Fatalf("%s: multiplier at k=%d (%s) not greater than at k=%d (%s)", d, k, m, k-1, prev)
			}
			prev = m
		}
	}
}

func TestMultiplierAtRejectsInvalidInput(t *testing.T) {
	for _, level := range []int{-1, 0, 11} {
		if _, err := MultiplierAt(Easy, level); !errors.Is(err, ErrInvalidLevel) {
			t.Fatalf("level %d: err = %v, want ErrInvalidLevel", level, err)
		}
	}
	if _, err := MultiplierAt("EXPERT", 1); !errors.Is(err, ErrInvalidDifficulty) {
		t.Fatalf("err = %v, want ErrInvalidDifficulty", err)
	}
}
