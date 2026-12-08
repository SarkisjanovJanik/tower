package money

import (
	"errors"
	"math"
	"testing"
)

func TestParseValid(t *testing.T) {
	cases := map[string]Money{
		"0.00":               0,
		"0.10":               10,
		"12.50":              1250,
		"1000.00":            100000,
		"999999999999999.99": 99999999999999999,
	}
	for in, want := range cases {
		got, err := Parse(in)
		if err != nil {
			t.Fatalf("Parse(%q) unexpected error: %v", in, err)
		}
		if got != want {
			t.Fatalf("Parse(%q) = %d, want %d", in, got, want)
		}
		if got.String() != in {
			t.Fatalf("round trip: %q -> %q", in, got.String())
		}
	}
}

func TestParseInvalid(t *testing.T) {
	bad := []string{
		"", "12", "12.5", "12.500", "-1.00", "+1.00", "01.00", ".50", "1.", "1,00",
		" 1.00", "1.00 ", "1e2", "abc", "1000000000000000.00",
	}
	for _, in := range bad {
		if _, err := Parse(in); !errors.Is(err, ErrInvalidFormat) {
			t.Fatalf("Parse(%q) error = %v, want ErrInvalidFormat", in, err)
		}
	}
}

func TestValidateBet(t *testing.T) {
	ok := []Money{10, 11, 1250, 100000}
	for _, m := range ok {
		if err := ValidateBet(m); err != nil {
			t.Fatalf("ValidateBet(%s) = %v, want nil", m, err)
		}
	}
	bad := []Money{0, 9, 100001}
	for _, m := range bad {
		if err := ValidateBet(m); !errors.Is(err, ErrBetOutOfRange) {
			t.Fatalf("ValidateBet(%s) = %v, want ErrBetOutOfRange", m, err)
		}
	}
}

func TestMulHundredthsFloors(t *testing.T) {
	cases := []struct {
		bet  Money
		mult int64
		want Money
	}{
		{100, 194, 194},
		{10, 129, 12},
		{1250, 194, 2425},
		{999, 133, 1328},
		{100000, 99328, 99328000},
	}
	for _, c := range cases {
		got, err := c.bet.MulHundredths(c.mult)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != c.want {
			t.Fatalf("%s × %d/100 = %s, want %s", c.bet, c.mult, got, c.want)
		}
	}
}

func TestMulHundredthsOverflow(t *testing.T) {
	if _, err := Money(1 << 62).MulHundredths(4); !errors.Is(err, ErrOverflow) {
		t.Fatalf("expected ErrOverflow, got %v", err)
	}
}

func TestMulHundredthsZero(t *testing.T) {
	got, err := Money(1250).MulHundredths(0)
	if err != nil || got != 0 {
		t.Fatalf("12.50 × 0 = %s, %v; want 0.00, nil", got, err)
	}
	got, err = Money(0).MulHundredths(194)
	if err != nil || got != 0 {
		t.Fatalf("0.00 × 1.94 = %s, %v; want 0.00, nil", got, err)
	}
}

func TestMulHundredthsRejectsNegative(t *testing.T) {
	if _, err := Money(-100).MulHundredths(194); err == nil {
		t.Fatal("expected error for negative amount")
	}
	if _, err := Money(100).MulHundredths(-194); err == nil {
		t.Fatal("expected error for negative multiplier")
	}
}

func TestStringNegative(t *testing.T) {
	cases := map[Money]string{
		-5:            "-0.05",
		-1250:         "-12.50",
		math.MinInt64: "-92233720368547758.08",
		math.MaxInt64: "92233720368547758.07",
	}
	for in, want := range cases {
		if got := in.String(); got != want {
			t.Fatalf("Money(%d).String() = %q, want %q", int64(in), got, want)
		}
	}
}
