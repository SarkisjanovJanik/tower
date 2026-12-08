package wallettest

import (
	"context"
	"errors"
	"math"
	"sync"
	"testing"

	"github.com/SarkisjanovJanik/tower/money"
	"github.com/SarkisjanovJanik/tower/wallet"
)

const player = "p1"

func newFake(t *testing.T) *Fake {
	t.Helper()
	f := New()
	f.SetBalance(player, 1000)
	return f
}

func TestDebitIsIdempotentByTxID(t *testing.T) {
	f := newFake(t)
	ctx := context.Background()
	for range 3 {
		if err := f.Debit(ctx, "bet:r1", player, 100); err != nil {
			t.Fatal(err)
		}
	}
	if got := f.Balance(player); got != 900 {
		t.Fatalf("balance = %s, want 9.00", got)
	}
	if f.Calls(OpDebit) != 3 || f.Applied(OpDebit) != 1 {
		t.Fatalf("calls = %d, applied = %d", f.Calls(OpDebit), f.Applied(OpDebit))
	}
}

func TestCreditIsIdempotentByTxID(t *testing.T) {
	f := newFake(t)
	ctx := context.Background()
	for range 3 {
		if err := f.Credit(ctx, "win:r1", player, 250); err != nil {
			t.Fatal(err)
		}
	}
	if got := f.Balance(player); got != 1250 {
		t.Fatalf("balance = %s, want 12.50", got)
	}
}

func TestDebitInsufficientFundsMovesNothing(t *testing.T) {
	f := newFake(t)
	err := f.Debit(context.Background(), "bet:r1", player, 1001)
	if !errors.Is(err, wallet.ErrInsufficientFunds) {
		t.Fatalf("err = %v, want ErrInsufficientFunds", err)
	}
	if got := f.Balance(player); got != 1000 {
		t.Fatalf("balance = %s, want 10.00", got)
	}
}

func TestRejectedDebitStaysRejectedForItsTxID(t *testing.T) {
	f := newFake(t)
	ctx := context.Background()
	if err := f.Debit(ctx, "bet:r1", player, 1001); !errors.Is(err, wallet.ErrInsufficientFunds) {
		t.Fatalf("err = %v, want ErrInsufficientFunds", err)
	}
	f.SetBalance(player, 5000)
	if err := f.Debit(ctx, "bet:r1", player, 1001); !errors.Is(err, wallet.ErrInsufficientFunds) {
		t.Fatalf("retry after top-up: err = %v, want ErrInsufficientFunds", err)
	}
	if err := f.Rollback(ctx, "bet:r1"); err != nil {
		t.Fatal(err)
	}
	if got := f.Balance(player); got != 5000 || f.Applied(OpDebit) != 0 {
		t.Fatalf("balance = %s, applied debits = %d; want 50.00 and 0", got, f.Applied(OpDebit))
	}
	if err := f.Debit(ctx, "bet:r2", player, 1001); err != nil {
		t.Fatalf("new txID: %v", err)
	}
}

func TestTimeoutAfterApplyMovesMoneyOnce(t *testing.T) {
	f := newFake(t)
	ctx := context.Background()
	f.InjectFault(OpDebit, TimeoutAfterApply)
	if err := f.Debit(ctx, "bet:r1", player, 100); !errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v, want ErrTimeout", err)
	}
	if got := f.Balance(player); got != 900 {
		t.Fatalf("balance after timeout = %s, want 9.00 (money moved)", got)
	}
	if err := f.Debit(ctx, "bet:r1", player, 100); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if got := f.Balance(player); got != 900 {
		t.Fatalf("balance after retry = %s, want 9.00 (no second move)", got)
	}
}

func TestTimeoutBeforeApplyMovesNothing(t *testing.T) {
	f := newFake(t)
	ctx := context.Background()
	f.InjectFault(OpCredit, TimeoutBeforeApply)
	if err := f.Credit(ctx, "win:r1", player, 100); !errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v, want ErrTimeout", err)
	}
	if got := f.Balance(player); got != 1000 {
		t.Fatalf("balance = %s, want 10.00", got)
	}
	if err := f.Credit(ctx, "win:r1", player, 100); err != nil {
		t.Fatal(err)
	}
	if got := f.Balance(player); got != 1100 {
		t.Fatalf("balance = %s, want 11.00", got)
	}
}

func TestFaultsAreConsumedInOrder(t *testing.T) {
	f := newFake(t)
	ctx := context.Background()
	f.InjectFault(OpDebit, TimeoutBeforeApply)
	f.InjectFault(OpDebit, TimeoutAfterApply)
	if err := f.Debit(ctx, "bet:r1", player, 100); !errors.Is(err, ErrTimeout) || f.Balance(player) != 1000 {
		t.Fatalf("first call: err = %v, balance = %s", err, f.Balance(player))
	}
	if err := f.Debit(ctx, "bet:r1", player, 100); !errors.Is(err, ErrTimeout) || f.Balance(player) != 900 {
		t.Fatalf("second call: err = %v, balance = %s", err, f.Balance(player))
	}
	if err := f.Debit(ctx, "bet:r1", player, 100); err != nil || f.Balance(player) != 900 {
		t.Fatalf("third call: err = %v, balance = %s", err, f.Balance(player))
	}
}

func TestTxIDReuseWithDifferentParametersIsRejected(t *testing.T) {
	f := newFake(t)
	ctx := context.Background()
	if err := f.Debit(ctx, "tx", player, 100); err != nil {
		t.Fatal(err)
	}
	f.SetBalance("p2", 1000)
	cases := []func() error{
		func() error { return f.Debit(ctx, "tx", player, 200) },
		func() error { return f.Debit(ctx, "tx", "p2", 100) },
		func() error { return f.Credit(ctx, "tx", player, 100) },
	}
	for i, call := range cases {
		if err := call(); !errors.Is(err, ErrTxConflict) {
			t.Fatalf("case %d: err = %v, want ErrTxConflict", i, err)
		}
	}
}

func TestRollbackRefundsOnce(t *testing.T) {
	f := newFake(t)
	ctx := context.Background()
	if err := f.Debit(ctx, "bet:r1", player, 100); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := f.Rollback(ctx, "bet:r1"); err != nil {
			t.Fatal(err)
		}
	}
	if got := f.Balance(player); got != 1000 {
		t.Fatalf("balance = %s, want 10.00", got)
	}
	if err := f.Debit(ctx, "bet:r1", player, 100); !errors.Is(err, ErrTxRolledBack) {
		t.Fatalf("debit after rollback: err = %v, want ErrTxRolledBack", err)
	}
}

func TestRollbackBeforeDebitBlocksLateDebit(t *testing.T) {
	f := newFake(t)
	ctx := context.Background()
	if err := f.Rollback(ctx, "bet:r1"); err != nil {
		t.Fatal(err)
	}
	if err := f.Debit(ctx, "bet:r1", player, 100); !errors.Is(err, ErrTxRolledBack) {
		t.Fatalf("late debit: err = %v, want ErrTxRolledBack", err)
	}
	if got := f.Balance(player); got != 1000 {
		t.Fatalf("balance = %s, want 10.00", got)
	}
}

func TestCanceledContextMovesNothing(t *testing.T) {
	f := newFake(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := f.Debit(ctx, "bet:r1", player, 100); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if got := f.Balance(player); got != 1000 || f.Calls(OpDebit) != 0 {
		t.Fatalf("balance = %s, calls = %d", got, f.Calls(OpDebit))
	}
}

func TestConcurrentDebitsWithSameTxIDMoveMoneyOnce(t *testing.T) {
	f := newFake(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() {
			if err := f.Debit(ctx, "bet:r1", player, 100); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if got := f.Balance(player); got != 900 {
		t.Fatalf("balance = %s, want 9.00", got)
	}
}

func TestNonPositiveAmountsAreRejectedWithoutSideEffects(t *testing.T) {
	ctx := context.Background()
	for _, amount := range []money.Money{0, -100} {
		f := newFake(t)
		f.InjectFault(OpDebit, TimeoutAfterApply)
		if err := f.Debit(ctx, "bet:r1", player, amount); !errors.Is(err, ErrInvalidAmount) {
			t.Fatalf("Debit(%s): err = %v, want ErrInvalidAmount", amount, err)
		}
		if err := f.Credit(ctx, "win:r1", player, amount); !errors.Is(err, ErrInvalidAmount) {
			t.Fatalf("Credit(%s): err = %v, want ErrInvalidAmount", amount, err)
		}
		if f.Balance(player) != 1000 || f.Applied(OpDebit) != 0 || f.Applied(OpCredit) != 0 {
			t.Fatalf("amount %s changed state: balance=%s", amount, f.Balance(player))
		}
		if err := f.Debit(ctx, "bet:r1", player, 100); !errors.Is(err, ErrTimeout) {
			t.Fatalf("fault must not be consumed by a rejected call, got %v", err)
		}
	}
}

func TestCreditOverflowIsRejectedWithoutSideEffects(t *testing.T) {
	f := New()
	f.SetBalance(player, math.MaxInt64-50)
	if err := f.Credit(context.Background(), "win:r1", player, 100); !errors.Is(err, ErrOverflow) {
		t.Fatalf("err = %v, want ErrOverflow", err)
	}
	if f.Balance(player) != math.MaxInt64-50 || f.Applied(OpCredit) != 0 {
		t.Fatalf("overflowing credit changed state: balance=%d applied=%d", f.Balance(player), f.Applied(OpCredit))
	}
}

func TestRollbackOverflowIsRejectedWithoutSideEffects(t *testing.T) {
	f := newFake(t)
	ctx := context.Background()
	if err := f.Debit(ctx, "bet:r1", player, 100); err != nil {
		t.Fatal(err)
	}
	f.SetBalance(player, math.MaxInt64-50)
	if err := f.Rollback(ctx, "bet:r1"); !errors.Is(err, ErrOverflow) {
		t.Fatalf("err = %v, want ErrOverflow", err)
	}
	if f.Balance(player) != math.MaxInt64-50 {
		t.Fatalf("balance changed: %d", f.Balance(player))
	}
	f.SetBalance(player, 0)
	if err := f.Rollback(ctx, "bet:r1"); err != nil {
		t.Fatalf("rollback after overflow must still be possible: %v", err)
	}
	if f.Balance(player) != 100 {
		t.Fatalf("balance = %s, want 1.00", f.Balance(player))
	}
}
