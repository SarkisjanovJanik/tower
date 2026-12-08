package money

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
)

type Money int64

const (
	MinBet Money = 10
	MaxBet Money = 100000
)

var (
	ErrInvalidFormat = errors.New("money: invalid format, expected decimal string with 2 places, e.g. \"12.50\"")
	ErrBetOutOfRange = errors.New("money: bet out of range [0.10, 1000.00]")
	ErrOverflow      = errors.New("money: overflow")
)

var moneyRe = regexp.MustCompile(`^(0|[1-9][0-9]{0,14})\.([0-9]{2})$`)

func Parse(s string) (Money, error) {
	m := moneyRe.FindStringSubmatch(s)
	if m == nil {
		return 0, ErrInvalidFormat
	}
	units, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return 0, ErrInvalidFormat
	}
	cents, err := strconv.ParseInt(m[2], 10, 64)
	if err != nil {
		return 0, ErrInvalidFormat
	}
	return Money(units*100 + cents), nil
}

func (m Money) String() string {
	sign := ""
	u := uint64(m)
	if m < 0 {
		sign = "-"
		u = -u
	}
	return fmt.Sprintf("%s%d.%02d", sign, u/100, u%100)
}

func ValidateBet(m Money) error {
	if m < MinBet || m > MaxBet {
		return ErrBetOutOfRange
	}
	return nil
}

func (m Money) MulHundredths(h int64) (Money, error) {
	if m < 0 || h < 0 {
		return 0, fmt.Errorf("money: negative operand in MulHundredths: %d * %d", m, h)
	}
	if h != 0 && int64(m) > math.MaxInt64/h {
		return 0, ErrOverflow
	}
	return Money(int64(m) * h / 100), nil
}
