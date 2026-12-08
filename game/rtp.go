package game

import (
	"math/big"

	"github.com/SarkisjanovJanik/tower/money"
)

func ExactRTP(d Difficulty, cashOutLevel int, bet money.Money) (*big.Rat, error) {
	if err := money.ValidateBet(bet); err != nil {
		return nil, err
	}
	m, err := MultiplierAt(d, cashOutLevel)
	if err != nil {
		return nil, err
	}
	payout, err := bet.MulHundredths(int64(m))
	if err != nil {
		return nil, err
	}
	n := int64(d.Tiles())
	survival := new(big.Rat).SetFrac(
		new(big.Int).Exp(big.NewInt(n-1), big.NewInt(int64(cashOutLevel)), nil),
		new(big.Int).Exp(big.NewInt(n), big.NewInt(int64(cashOutLevel)), nil),
	)
	rtp := new(big.Rat).Mul(survival, big.NewRat(int64(payout), int64(bet)))
	return rtp, nil
}
