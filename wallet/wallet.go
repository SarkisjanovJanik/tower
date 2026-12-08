package wallet

import (
	"context"
	"errors"

	"github.com/SarkisjanovJanik/tower/money"
)

var ErrInsufficientFunds = errors.New("wallet: insufficient funds")

type Wallet interface {
	Debit(ctx context.Context, txID, playerID string, amount money.Money) error
	Credit(ctx context.Context, txID, playerID string, amount money.Money) error
	Rollback(ctx context.Context, txID string) error
}
