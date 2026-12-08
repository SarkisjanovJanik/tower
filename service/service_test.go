package service_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SarkisjanovJanik/tower/fair"
	"github.com/SarkisjanovJanik/tower/game"
	"github.com/SarkisjanovJanik/tower/money"
	"github.com/SarkisjanovJanik/tower/postgres"
	"github.com/SarkisjanovJanik/tower/postgres/postgrestest"
	"github.com/SarkisjanovJanik/tower/service"
	"github.com/SarkisjanovJanik/tower/wallet/wallettest"
)

const (
	serverSeed = "a3f1c2e4b5d6978812345678abcdef0123456789abcdef0123456789abcdef01"
	clientSeed = "player-seed-1"
	balance    = money.Money(100000)
)

var (
	db        *postgrestest.DB
	store     *postgres.Store
	day1      = time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	easyTraps = []int{2, 1, 1, 3, 2, 1, 0, 0, 2, 1}
)

func TestMain(m *testing.M) {
	ctx := context.Background()
	var err error
	db, err = postgrestest.Start(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := postgres.EnsureDailyPartitions(ctx, db.Pool, day1.AddDate(0, 0, -1), 4); err != nil {
		fmt.Fprintln(os.Stderr, err)
		db.Close()
		os.Exit(1)
	}
	store = postgres.New(db.Pool)
	code := m.Run()
	db.Close()
	os.Exit(code)
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

type env struct {
	svc    *service.Service
	wallet *wallettest.Fake
	clock  *clock
	player string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{
		wallet: wallettest.New(),
		clock:  &clock{t: day1},
		player: "player-" + uuid.NewString(),
	}
	e.wallet.SetBalance(e.player, balance)
	e.svc = service.New(store, e.wallet, service.Options{
		Now:           e.clock.Now,
		NewServerSeed: func() (string, error) { return serverSeed, nil },
	})
	return e
}

func (e *env) start(t *testing.T, key, bet string) service.Round {
	t.Helper()
	r, err := e.svc.StartRound(context.Background(), e.player, key, bet, "EASY", clientSeed)
	if err != nil {
		t.Fatalf("StartRound(%s): %v", key, err)
	}
	return r
}

func (e *env) pick(t *testing.T, roundID string, tile int) service.Round {
	t.Helper()
	r, err := e.svc.Pick(context.Background(), e.player, roundID, tile)
	if err != nil {
		t.Fatalf("Pick(%d): %v", tile, err)
	}
	return r
}

func (e *env) climb(t *testing.T, roundID string, levels int) service.Round {
	t.Helper()
	var r service.Round
	for level := range levels {
		r = e.pick(t, roundID, safeTile(level))
	}
	return r
}

func (e *env) assertBalance(t *testing.T, want string) {
	t.Helper()
	if got := e.wallet.Balance(e.player).String(); got != want {
		t.Fatalf("balance = %s, want %s", got, want)
	}
}

func safeTile(level int) int {
	if easyTraps[level] == 0 {
		return 1
	}
	return 0
}

func TestStartRoundDebitsBetAndReturnsActiveRound(t *testing.T) {
	e := newEnv(t)
	r := e.start(t, "k1", "12.50")
	if r.Status != service.StatusActive || r.Bet != "12.50" || r.Level != 0 || r.Multiplier != "0.00" || r.NextMultiplier != "1.29" {
		t.Fatalf("unexpected round: %+v", r)
	}
	e.assertBalance(t, "987.50")
}

func TestRule1SameKeyReturnsSameRoundAndDebitsOnce(t *testing.T) {
	e := newEnv(t)
	first := e.start(t, "k1", "1.00")
	second := e.start(t, "k1", "1.00")
	if first.ID != second.ID {
		t.Fatalf("ids differ: %s vs %s", first.ID, second.ID)
	}
	e.assertBalance(t, "999.00")
	if got := e.wallet.Applied(wallettest.OpDebit); got != 1 {
		t.Fatalf("debits applied = %d, want 1", got)
	}
}

func TestRule1ReplayReturnsSameCreatedAtAsFirstResponse(t *testing.T) {
	e := newEnv(t)
	e.clock.Set(day1.Add(123456789 * time.Nanosecond))
	first := e.start(t, "k1", "1.00")
	replay := e.start(t, "k1", "1.00")
	if !first.CreatedAt.Equal(replay.CreatedAt) {
		t.Fatalf("created at differs: %s vs %s", first.CreatedAt, replay.CreatedAt)
	}
}

func TestRule1SameKeyAfterRoundEndedReturnsFinishedRound(t *testing.T) {
	e := newEnv(t)
	r := e.start(t, "k1", "1.00")
	e.pick(t, r.ID, easyTraps[0])
	replay := e.start(t, "k1", "1.00")
	if replay.ID != r.ID || replay.Status != service.StatusLost {
		t.Fatalf("replay = %+v, want the lost round", replay)
	}
	e.assertBalance(t, "999.00")
}

func TestRule1SameKeyWithDifferentParametersIsRejected(t *testing.T) {
	e := newEnv(t)
	e.start(t, "k1", "1.00")
	ctx := context.Background()
	cases := []struct{ bet, difficulty, clientSeed string }{
		{"2.00", "EASY", clientSeed},
		{"1.00", "HARD", clientSeed},
		{"1.00", "EASY", "other-seed"},
	}
	for _, c := range cases {
		_, err := e.svc.StartRound(ctx, e.player, "k1", c.bet, c.difficulty, c.clientSeed)
		if !errors.Is(err, service.ErrIdempotencyMismatch) {
			t.Fatalf("%+v: err = %v, want ErrIdempotencyMismatch", c, err)
		}
	}
	e.assertBalance(t, "999.00")
}

func TestRule1ConcurrentSameKeyDebitsOnce(t *testing.T) {
	e := newEnv(t)
	results := concurrently(20, func(int) (service.Round, error) {
		return e.svc.StartRound(context.Background(), e.player, "k1", "1.00", "EASY", clientSeed)
	})
	ids := map[string]bool{}
	for _, res := range results {
		if res.err != nil {
			t.Fatalf("every call with the same key must succeed, got %v", res.err)
		}
		ids[res.round.ID] = true
	}
	if len(ids) != 1 {
		t.Fatalf("distinct rounds = %d, want 1", len(ids))
	}
	e.assertBalance(t, "999.00")
	if got := e.wallet.Applied(wallettest.OpDebit); got != 1 {
		t.Fatalf("debits applied = %d, want 1", got)
	}
}

func TestRule2OneActiveRoundPerPlayer(t *testing.T) {
	e := newEnv(t)
	r := e.start(t, "k1", "1.00")
	_, err := e.svc.StartRound(context.Background(), e.player, "k2", "1.00", "EASY", clientSeed)
	if !errors.Is(err, service.ErrActiveRoundExists) {
		t.Fatalf("err = %v, want ErrActiveRoundExists", err)
	}
	e.assertBalance(t, "999.00")
	e.pick(t, r.ID, easyTraps[0])
	e.start(t, "k2", "1.00")
}

func TestRule2HoldsAcrossMidnight(t *testing.T) {
	e := newEnv(t)
	e.clock.Set(time.Date(2030, 1, 1, 23, 59, 59, 999_000_000, time.UTC))
	first := e.start(t, "k1", "1.00")
	e.clock.Set(time.Date(2030, 1, 2, 0, 0, 0, 1_000_000, time.UTC))
	_, err := e.svc.StartRound(context.Background(), e.player, "k2", "1.00", "EASY", clientSeed)
	if !errors.Is(err, service.ErrActiveRoundExists) {
		t.Fatalf("new key after midnight: err = %v, want ErrActiveRoundExists", err)
	}
	if replay := e.start(t, "k1", "1.00"); replay.ID != first.ID {
		t.Fatalf("same key after midnight returned %s, want %s", replay.ID, first.ID)
	}
	e.assertBalance(t, "999.00")
}

func TestRule2ConcurrentDifferentKeysStartOneRound(t *testing.T) {
	e := newEnv(t)
	results := concurrently(20, func(i int) (service.Round, error) {
		return e.svc.StartRound(context.Background(), e.player, fmt.Sprintf("k%d", i), "1.00", "EASY", clientSeed)
	})
	started := 0
	for _, res := range results {
		switch {
		case res.err == nil:
			started++
		case !errors.Is(res.err, service.ErrActiveRoundExists):
			t.Fatalf("unexpected error: %v", res.err)
		}
	}
	if started != 1 {
		t.Fatalf("started rounds = %d, want 1", started)
	}
	e.assertBalance(t, "999.00")
}

func TestRule3ConcurrentCashOutPaysOnce(t *testing.T) {
	e := newEnv(t)
	r := e.start(t, "k1", "10.00")
	e.climb(t, r.ID, 2)
	results := concurrently(20, func(int) (service.Round, error) {
		return e.svc.CashOut(context.Background(), e.player, r.ID)
	})
	for _, res := range results {
		if res.err != nil && !errors.Is(res.err, service.ErrConflict) {
			t.Fatalf("unexpected error: %v", res.err)
		}
		if res.err == nil && (res.round.Status != service.StatusCashedOut || res.round.Payout != "17.20") {
			t.Fatalf("unexpected round: %+v", res.round)
		}
	}
	if got := e.wallet.Applied(wallettest.OpCredit); got != 1 {
		t.Fatalf("credits applied = %d, want 1", got)
	}
	e.assertBalance(t, "1007.20")
}

func TestRule3ConcurrentPicksHaveNoLostUpdates(t *testing.T) {
	e := newEnv(t)
	r := e.start(t, "k1", "1.00")
	results := concurrently(20, func(int) (service.Round, error) {
		return e.svc.Pick(context.Background(), e.player, r.ID, safeTile(0))
	})
	applied := 0
	for _, res := range results {
		switch {
		case res.err == nil:
			applied++
		case errors.Is(res.err, service.ErrConflict), errors.Is(res.err, game.ErrRoundNotActive), errors.Is(res.err, service.ErrRoundNotActive):
		default:
			t.Fatalf("unexpected error: %v", res.err)
		}
	}
	final, err := store.GetRound(context.Background(), e.player, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if applied == 0 || len(final.Game.Picks) != applied || final.Version != int64(applied)+1 {
		t.Fatalf("applied = %d, picks = %v, version = %d", applied, final.Game.Picks, final.Version)
	}
}

func TestRule3ConcurrentPickAndCashOutPayAtMostOnce(t *testing.T) {
	e := newEnv(t)
	r := e.start(t, "k1", "1.00")
	e.climb(t, r.ID, 1)
	results := concurrently(20, func(i int) (service.Round, error) {
		if i%2 == 0 {
			return e.svc.CashOut(context.Background(), e.player, r.ID)
		}
		return e.svc.Pick(context.Background(), e.player, r.ID, easyTraps[1])
	})
	for _, res := range results {
		if res.err != nil && !errors.Is(res.err, service.ErrConflict) && !errors.Is(res.err, service.ErrRoundNotActive) {
			t.Fatalf("unexpected error: %v", res.err)
		}
	}
	final, err := store.GetRound(context.Background(), e.player, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	credits := e.wallet.Applied(wallettest.OpCredit)
	switch final.Game.Status {
	case game.Lost:
		if credits != 0 {
			t.Fatalf("lost round was paid %d times", credits)
		}
		e.assertBalance(t, "999.00")
	case game.CashedOut:
		if credits != 1 || final.WalletStatus != service.Credited {
			t.Fatalf("credits = %d, wallet = %s", credits, final.WalletStatus)
		}
		e.assertBalance(t, "1000.29")
	default:
		t.Fatalf("round must have ended, got %s", final.Game.Status)
	}
}

func TestRule4DebitAppliedButTimedOutIsCompletedByRetry(t *testing.T) {
	e := newEnv(t)
	e.wallet.InjectFault(wallettest.OpDebit, wallettest.TimeoutAfterApply)
	_, err := e.svc.StartRound(context.Background(), e.player, "k1", "1.00", "EASY", clientSeed)
	if !errors.Is(err, service.ErrWalletUnavailable) {
		t.Fatalf("err = %v, want ErrWalletUnavailable", err)
	}
	e.assertBalance(t, "999.00")

	r := e.start(t, "k1", "1.00")
	if r.Status != service.StatusActive {
		t.Fatalf("status after retry = %s, want ACTIVE", r.Status)
	}
	e.assertBalance(t, "999.00")
	if got := e.wallet.Applied(wallettest.OpDebit); got != 1 {
		t.Fatalf("debits applied = %d, want 1", got)
	}
}

func TestRule4PendingDebitIsCompletedByPick(t *testing.T) {
	e := newEnv(t)
	e.wallet.InjectFault(wallettest.OpDebit, wallettest.TimeoutAfterApply)
	_, err := e.svc.StartRound(context.Background(), e.player, "k1", "1.00", "EASY", clientSeed)
	if !errors.Is(err, service.ErrWalletUnavailable) {
		t.Fatalf("err = %v", err)
	}
	var roundID string
	if err := db.Pool.QueryRow(context.Background(),
		`SELECT round_id::text FROM active_rounds WHERE player_id = $1`, e.player).Scan(&roundID); err != nil {
		t.Fatal(err)
	}
	r := e.pick(t, roundID, safeTile(0))
	if r.Status != service.StatusActive || r.Level != 1 {
		t.Fatalf("round = %+v", r)
	}
	e.assertBalance(t, "999.00")
}

func TestRule4DebitTimeoutWithoutApplyDebitsOnceOnRetry(t *testing.T) {
	e := newEnv(t)
	e.wallet.InjectFault(wallettest.OpDebit, wallettest.TimeoutBeforeApply)
	if _, err := e.svc.StartRound(context.Background(), e.player, "k1", "1.00", "EASY", clientSeed); !errors.Is(err, service.ErrWalletUnavailable) {
		t.Fatalf("err = %v", err)
	}
	e.assertBalance(t, "1000.00")
	e.start(t, "k1", "1.00")
	e.assertBalance(t, "999.00")
}

func TestRule4InsufficientFundsTakesNoMoneyAndFreesSlot(t *testing.T) {
	e := newEnv(t)
	e.wallet.SetBalance(e.player, 50)
	ctx := context.Background()
	for i := range 2 {
		if _, err := e.svc.StartRound(ctx, e.player, "k1", "1.00", "EASY", clientSeed); !errors.Is(err, service.ErrInsufficientFunds) {
			t.Fatalf("attempt %d: err = %v, want ErrInsufficientFunds", i, err)
		}
	}
	e.assertBalance(t, "0.50")
	e.start(t, "k2", "0.50")
	e.assertBalance(t, "0.00")
}

func TestRule4CreditAppliedButTimedOutIsNeverLost(t *testing.T) {
	e := newEnv(t)
	r := e.start(t, "k1", "10.00")
	e.climb(t, r.ID, 2)
	e.wallet.InjectFault(wallettest.OpCredit, wallettest.TimeoutAfterApply)

	_, err := e.svc.CashOut(context.Background(), e.player, r.ID)
	if !errors.Is(err, service.ErrWalletUnavailable) {
		t.Fatalf("err = %v, want ErrWalletUnavailable", err)
	}
	e.assertBalance(t, "1007.20")
	pending, err := store.GetRound(context.Background(), e.player, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if pending.WalletStatus != service.CreditPending || pending.Game.Payout.String() != "17.20" {
		t.Fatalf("stored round = %s payout %s, want CREDIT_PENDING 17.20", pending.WalletStatus, pending.Game.Payout)
	}
	if _, err := e.svc.StartRound(context.Background(), e.player, "k2", "1.00", "EASY", clientSeed); !errors.Is(err, service.ErrActiveRoundExists) {
		t.Fatalf("new round while payout pending: err = %v, want ErrActiveRoundExists", err)
	}

	done, err := e.svc.CashOut(context.Background(), e.player, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if done.Status != service.StatusCashedOut || done.PayoutPending || done.Payout != "17.20" {
		t.Fatalf("round after retry = %+v", done)
	}
	e.assertBalance(t, "1007.20")
	if got := e.wallet.Applied(wallettest.OpCredit); got != 1 {
		t.Fatalf("credits applied = %d, want 1", got)
	}
	e.start(t, "k2", "1.00")
}

func TestRule4AutoCashOutCreditTimeoutIsCompletedByCashOut(t *testing.T) {
	e := newEnv(t)
	r := e.start(t, "k1", "1.00")
	e.climb(t, r.ID, game.Levels-1)
	e.wallet.InjectFault(wallettest.OpCredit, wallettest.TimeoutBeforeApply)
	if _, err := e.svc.Pick(context.Background(), e.player, r.ID, safeTile(game.Levels-1)); !errors.Is(err, service.ErrWalletUnavailable) {
		t.Fatalf("err = %v, want ErrWalletUnavailable", err)
	}
	e.assertBalance(t, "999.00")
	done, err := e.svc.CashOut(context.Background(), e.player, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if done.Status != service.StatusCashedOut || done.Payout != "17.22" || done.PayoutPending {
		t.Fatalf("round = %+v", done)
	}
	e.assertBalance(t, "1016.22")
}

func TestRule5SecretsHiddenWhileActiveAndRevealedAfterEnd(t *testing.T) {
	e := newEnv(t)
	r := e.start(t, "k1", "1.00")
	active := e.climb(t, r.ID, 2)
	for _, view := range []service.Round{r, active} {
		if view.ServerSeed != "" || view.Traps != nil {
			t.Fatalf("active round leaks secrets: %+v", view)
		}
		if view.ServerSeedHash != fair.HashServerSeed(serverSeed) {
			t.Fatalf("server seed hash = %s", view.ServerSeedHash)
		}
	}

	lost := e.pick(t, r.ID, easyTraps[2])
	if lost.Status != service.StatusLost || lost.ServerSeed != serverSeed || !slices.Equal(lost.Traps, easyTraps) {
		t.Fatalf("finished round does not reveal: %+v", lost)
	}
	if fair.HashServerSeed(lost.ServerSeed) != r.ServerSeedHash {
		t.Fatal("revealed seed does not match the hash shown at start")
	}

	e2 := newEnv(t)
	r2 := e2.start(t, "k1", "1.00")
	e2.climb(t, r2.ID, 1)
	cashed, err := e2.svc.CashOut(context.Background(), e2.player, r2.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cashed.ServerSeed != serverSeed || !slices.Equal(cashed.Traps, easyTraps) {
		t.Fatalf("cashed out round does not reveal: %+v", cashed)
	}
}

func TestActionsOnForeignOrFinishedRounds(t *testing.T) {
	e := newEnv(t)
	r := e.start(t, "k1", "1.00")
	ctx := context.Background()
	if _, err := e.svc.Pick(ctx, "someone-else", r.ID, 0); !errors.Is(err, service.ErrRoundNotFound) {
		t.Fatalf("foreign pick: err = %v, want ErrRoundNotFound", err)
	}
	if _, err := e.svc.CashOut(ctx, e.player, r.ID); !errors.Is(err, game.ErrNothingToCashOut) {
		t.Fatalf("cash out at level 0: err = %v, want ErrNothingToCashOut", err)
	}
	e.pick(t, r.ID, easyTraps[0])
	if _, err := e.svc.Pick(ctx, e.player, r.ID, 0); !errors.Is(err, service.ErrRoundNotActive) {
		t.Fatalf("pick after loss: err = %v, want ErrRoundNotActive", err)
	}
	if _, err := e.svc.CashOut(ctx, e.player, r.ID); !errors.Is(err, service.ErrRoundNotActive) {
		t.Fatalf("cash out after loss: err = %v, want ErrRoundNotActive", err)
	}
}

func TestStartRoundRejectsInvalidInput(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	cases := []struct {
		name                                 string
		player, key, bet, difficulty, client string
		want                                 error
	}{
		{"empty player", "", "k", "1.00", "EASY", clientSeed, service.ErrInvalidRequest},
		{"empty key", e.player, "", "1.00", "EASY", clientSeed, service.ErrInvalidRequest},
		{"bad bet format", e.player, "k", "1", "EASY", clientSeed, money.ErrInvalidFormat},
		{"bet too small", e.player, "k", "0.09", "EASY", clientSeed, money.ErrBetOutOfRange},
		{"bad difficulty", e.player, "k", "1.00", "easy", clientSeed, game.ErrInvalidDifficulty},
		{"bad client seed", e.player, "k", "1.00", "EASY", "a b", fair.ErrInvalidClientSeed},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := e.svc.StartRound(ctx, c.player, c.key, c.bet, c.difficulty, c.client); !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
		})
	}
	e.assertBalance(t, "1000.00")
}

type readBarrier struct {
	service.Repository
	n       int64
	arrived atomic.Int64
	wg      sync.WaitGroup
}

func newReadBarrier(n int) *readBarrier {
	b := &readBarrier{Repository: store, n: int64(n)}
	b.wg.Add(n)
	return b
}

func (b *readBarrier) GetRound(ctx context.Context, playerID, roundID string) (service.Record, error) {
	rec, err := b.Repository.GetRound(ctx, playerID, roundID)
	if b.arrived.Add(1) <= b.n {
		b.wg.Done()
		b.wg.Wait()
	}
	return rec, err
}

func (e *env) withRepository(repo service.Repository) *service.Service {
	return service.New(repo, e.wallet, service.Options{
		Now:           e.clock.Now,
		NewServerSeed: func() (string, error) { return serverSeed, nil },
	})
}

func assertExactlyOneApplied(t *testing.T, results []result) {
	t.Helper()
	applied := 0
	for _, res := range results {
		switch {
		case res.err == nil:
			applied++
		case !errors.Is(res.err, service.ErrConflict):
			t.Fatalf("loser must get ErrConflict, got %v", res.err)
		}
	}
	if applied != 1 {
		t.Fatalf("applied actions = %d, want exactly 1", applied)
	}
}

func TestRule3PicksReadingSameVersionApplyExactlyOne(t *testing.T) {
	const n = 20
	e := newEnv(t)
	r := e.start(t, "k1", "1.00")
	svc := e.withRepository(newReadBarrier(n))
	results := concurrently(n, func(int) (service.Round, error) {
		return svc.Pick(context.Background(), e.player, r.ID, safeTile(0))
	})
	assertExactlyOneApplied(t, results)
	final, err := store.GetRound(context.Background(), e.player, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if final.Game.Level != 1 || len(final.Game.Picks) != 1 {
		t.Fatalf("level = %d, picks = %v; want one action", final.Game.Level, final.Game.Picks)
	}
}

func TestRule3PickAndCashOutReadingSameVersionApplyExactlyOne(t *testing.T) {
	const n = 20
	e := newEnv(t)
	r := e.start(t, "k1", "1.00")
	e.climb(t, r.ID, 1)
	svc := e.withRepository(newReadBarrier(n))
	results := concurrently(n, func(i int) (service.Round, error) {
		if i%2 == 0 {
			return svc.CashOut(context.Background(), e.player, r.ID)
		}
		return svc.Pick(context.Background(), e.player, r.ID, safeTile(1))
	})
	assertExactlyOneApplied(t, results)
	final, err := store.GetRound(context.Background(), e.player, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	switch {
	case final.Game.Status == game.CashedOut && final.Game.Level == 1:
		if e.wallet.Applied(wallettest.OpCredit) != 1 {
			t.Fatalf("credits = %d, want 1", e.wallet.Applied(wallettest.OpCredit))
		}
	case final.Game.Status == game.Active && final.Game.Level == 2:
		if e.wallet.Applied(wallettest.OpCredit) != 0 {
			t.Fatalf("credits = %d, want 0", e.wallet.Applied(wallettest.OpCredit))
		}
	default:
		t.Fatalf("unexpected final state: status=%s level=%d", final.Game.Status, final.Game.Level)
	}
}

func TestRule3PicksOnPendingDebitApplyExactlyOne(t *testing.T) {
	const n = 20
	for range 5 {
		e := newEnv(t)
		e.wallet.InjectFault(wallettest.OpDebit, wallettest.TimeoutAfterApply)
		if _, err := e.svc.StartRound(context.Background(), e.player, "k1", "1.00", "EASY", clientSeed); !errors.Is(err, service.ErrWalletUnavailable) {
			t.Fatalf("err = %v", err)
		}
		var roundID string
		if err := db.Pool.QueryRow(context.Background(),
			`SELECT round_id::text FROM active_rounds WHERE player_id = $1`, e.player).Scan(&roundID); err != nil {
			t.Fatal(err)
		}
		svc := e.withRepository(newReadBarrier(n))
		results := concurrently(n, func(int) (service.Round, error) {
			return svc.Pick(context.Background(), e.player, roundID, safeTile(0))
		})
		assertExactlyOneApplied(t, results)
		final, err := store.GetRound(context.Background(), e.player, roundID)
		if err != nil {
			t.Fatal(err)
		}
		if final.Game.Level != 1 || e.wallet.Applied(wallettest.OpDebit) != 1 {
			t.Fatalf("level = %d, debits = %d; want 1 and 1", final.Game.Level, e.wallet.Applied(wallettest.OpDebit))
		}
	}
}

type afterCreate struct {
	service.Repository
	hook func()
}

func (r *afterCreate) CreateRound(ctx context.Context, rec service.Record) (service.Record, bool, error) {
	stored, created, err := r.Repository.CreateRound(ctx, rec)
	r.hook()
	return stored, created, err
}

func TestRule1ReplayRacingWithPickReturnsCurrentRound(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.wallet.InjectFault(wallettest.OpDebit, wallettest.TimeoutAfterApply)
	if _, err := e.svc.StartRound(ctx, e.player, "k1", "1.00", "EASY", clientSeed); !errors.Is(err, service.ErrWalletUnavailable) {
		t.Fatalf("err = %v, want ErrWalletUnavailable", err)
	}
	var roundID string
	if err := db.Pool.QueryRow(ctx,
		`SELECT round_id::text FROM active_rounds WHERE player_id = $1`, e.player).Scan(&roundID); err != nil {
		t.Fatal(err)
	}
	svc := e.withRepository(&afterCreate{Repository: store, hook: func() {
		e.pick(t, roundID, safeTile(0))
	}})
	r, err := svc.StartRound(ctx, e.player, "k1", "1.00", "EASY", clientSeed)
	if err != nil {
		t.Fatalf("replay racing with a pick: %v", err)
	}
	if r.ID != roundID || r.Status != service.StatusActive || r.Level != 1 {
		t.Fatalf("round = %+v, want the same active round at level 1", r)
	}
	e.assertBalance(t, "999.00")
	if got := e.wallet.Applied(wallettest.OpDebit); got != 1 {
		t.Fatalf("debits applied = %d, want 1", got)
	}
}

type result struct {
	round service.Round
	err   error
}

func concurrently(n int, call func(i int) (service.Round, error)) []result {
	results := make([]result, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range results {
		wg.Go(func() {
			<-start
			results[i].round, results[i].err = call(i)
		})
	}
	close(start)
	wg.Wait()
	return results
}
