package wallettest

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"

	"github.com/SarkisjanovJanik/tower/money"
	"github.com/SarkisjanovJanik/tower/wallet"
)

var (
	ErrTimeout       = errors.New("wallettest: timeout")
	ErrTxConflict    = errors.New("wallettest: txID reused with different parameters")
	ErrTxRolledBack  = errors.New("wallettest: txID was rolled back")
	ErrUnknownPlayer = errors.New("wallettest: unknown player")
	ErrInvalidAmount = errors.New("wallettest: amount must be positive")
	ErrOverflow      = errors.New("wallettest: balance overflow")
)

type Op string

const (
	OpDebit    Op = "DEBIT"
	OpCredit   Op = "CREDIT"
	OpRollback Op = "ROLLBACK"
)

type Fault int

const (
	TimeoutBeforeApply Fault = iota + 1
	TimeoutAfterApply
)

type tx struct {
	op         Op
	playerID   string
	amount     money.Money
	rejected   bool
	rolledBack bool
}

type Fake struct {
	mu       sync.Mutex
	balances map[string]money.Money
	txs      map[string]*tx
	faults   map[Op][]Fault
	calls    map[Op]int
}

var _ wallet.Wallet = (*Fake)(nil)

func New() *Fake {
	return &Fake{
		balances: make(map[string]money.Money),
		txs:      make(map[string]*tx),
		faults:   make(map[Op][]Fault),
		calls:    make(map[Op]int),
	}
}

func (f *Fake) SetBalance(playerID string, amount money.Money) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.balances[playerID] = amount
}

func (f *Fake) Balance(playerID string) money.Money {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.balances[playerID]
}

func (f *Fake) InjectFault(op Op, fault Fault) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.faults[op] = append(f.faults[op], fault)
}

func (f *Fake) Calls(op Op) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[op]
}

func (f *Fake) Applied(op Op) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, t := range f.txs {
		if t.op == op && !t.rejected {
			n++
		}
	}
	return n
}

func (f *Fake) Debit(ctx context.Context, txID, playerID string, amount money.Money) error {
	if amount <= 0 {
		return ErrInvalidAmount
	}
	return f.call(ctx, OpDebit, func() error {
		if prev, ok := f.txs[txID]; ok {
			return checkReplay(prev, OpDebit, playerID, amount)
		}
		balance, ok := f.balances[playerID]
		if !ok {
			return ErrUnknownPlayer
		}
		if balance < amount {
			f.txs[txID] = &tx{op: OpDebit, playerID: playerID, amount: amount, rejected: true}
			return wallet.ErrInsufficientFunds
		}
		f.balances[playerID] = balance - amount
		f.txs[txID] = &tx{op: OpDebit, playerID: playerID, amount: amount}
		return nil
	})
}

func (f *Fake) Credit(ctx context.Context, txID, playerID string, amount money.Money) error {
	if amount <= 0 {
		return ErrInvalidAmount
	}
	return f.call(ctx, OpCredit, func() error {
		if prev, ok := f.txs[txID]; ok {
			return checkReplay(prev, OpCredit, playerID, amount)
		}
		balance, ok := f.balances[playerID]
		if !ok {
			return ErrUnknownPlayer
		}
		if balance > math.MaxInt64-amount {
			return ErrOverflow
		}
		f.balances[playerID] = balance + amount
		f.txs[txID] = &tx{op: OpCredit, playerID: playerID, amount: amount}
		return nil
	})
}

func (f *Fake) Rollback(ctx context.Context, txID string) error {
	return f.call(ctx, OpRollback, func() error {
		prev, ok := f.txs[txID]
		if !ok {
			f.txs[txID] = &tx{op: OpRollback}
			return nil
		}
		if prev.op == OpRollback {
			return nil
		}
		if prev.op != OpDebit {
			return fmt.Errorf("%w: rollback of %s", ErrTxConflict, prev.op)
		}
		if prev.rejected {
			prev.rolledBack = true
			return nil
		}
		if !prev.rolledBack {
			balance := f.balances[prev.playerID]
			if balance > math.MaxInt64-prev.amount {
				return ErrOverflow
			}
			prev.rolledBack = true
			f.balances[prev.playerID] = balance + prev.amount
		}
		return nil
	})
}

func (f *Fake) call(ctx context.Context, op Op, apply func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls[op]++
	fault := f.nextFault(op)
	if fault == TimeoutBeforeApply {
		return ErrTimeout
	}
	if err := apply(); err != nil {
		return err
	}
	if fault == TimeoutAfterApply {
		return ErrTimeout
	}
	return nil
}

func (f *Fake) nextFault(op Op) Fault {
	queue := f.faults[op]
	if len(queue) == 0 {
		return 0
	}
	f.faults[op] = queue[1:]
	return queue[0]
}

func checkReplay(prev *tx, op Op, playerID string, amount money.Money) error {
	if prev.rolledBack || prev.op == OpRollback {
		return ErrTxRolledBack
	}
	if prev.op != op || prev.playerID != playerID || prev.amount != amount {
		return ErrTxConflict
	}
	if prev.rejected {
		return wallet.ErrInsufficientFunds
	}
	return nil
}
