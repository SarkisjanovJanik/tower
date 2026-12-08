package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SarkisjanovJanik/tower/game"
	"github.com/SarkisjanovJanik/tower/postgres"
	"github.com/SarkisjanovJanik/tower/postgres/postgrestest"
	"github.com/SarkisjanovJanik/tower/service"
)

var (
	db    *postgrestest.DB
	store *postgres.Store
	day1  = time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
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

const easyTrap0 = 2

func newRecord(t *testing.T, playerID, key string, at time.Time) service.Record {
	t.Helper()
	g, err := game.NewRound(game.Easy, 100,
		"a3f1c2e4b5d6978812345678abcdef0123456789abcdef0123456789abcdef01", "player-seed-1")
	if err != nil {
		t.Fatal(err)
	}
	return service.Record{
		ID:             uuid.NewString(),
		PlayerID:       playerID,
		IdempotencyKey: key,
		CreatedAt:      at,
		UpdatedAt:      at,
		WalletStatus:   service.DebitPending,
		Game:           g,
	}
}

func newPlayer() string {
	return "player-" + uuid.NewString()
}

func mustCreate(t *testing.T, rec service.Record) service.Record {
	t.Helper()
	stored, created, err := store.CreateRound(context.Background(), rec)
	if err != nil {
		t.Fatal(err)
	}
	if !created {
		t.Fatal("expected a new round")
	}
	return stored
}

func TestCreateAndGetRoundTrip(t *testing.T) {
	ctx := context.Background()
	rec := mustCreate(t, newRecord(t, newPlayer(), "k1", day1))

	got, err := store.GetRound(ctx, rec.PlayerID, rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != rec.ID || !got.CreatedAt.Equal(rec.CreatedAt) || got.WalletStatus != service.DebitPending ||
		got.Version != 0 || got.Game.Bet != 100 || got.Game.Status != game.Active {
		t.Fatalf("round trip mismatch:\n got %+v\nwant %+v", got, rec)
	}
}

func TestRoundIsStoredInDailyPartition(t *testing.T) {
	rec := mustCreate(t, newRecord(t, newPlayer(), "k1", day1))
	var partition string
	err := db.Pool.QueryRow(context.Background(),
		`SELECT tableoid::regclass::text FROM rounds WHERE id = $1::uuid AND created_at = $2`,
		rec.ID, rec.CreatedAt).Scan(&partition)
	if err != nil {
		t.Fatal(err)
	}
	if want := postgres.PartitionName(day1); partition != want {
		t.Fatalf("partition = %s, want %s", partition, want)
	}
}

func TestSameIdempotencyKeyReturnsExistingRound(t *testing.T) {
	ctx := context.Background()
	player := newPlayer()
	first := mustCreate(t, newRecord(t, player, "k1", day1))

	second, created, err := store.CreateRound(ctx, newRecord(t, player, "k1", day1.Add(time.Second)))
	if err != nil {
		t.Fatal(err)
	}
	if created || second.ID != first.ID {
		t.Fatalf("created = %v, id = %s, want existing %s", created, second.ID, first.ID)
	}
	assertRoundCount(t, player, 1)
}

func TestSecondRoundWhileActiveIsRejected(t *testing.T) {
	player := newPlayer()
	mustCreate(t, newRecord(t, player, "k1", day1))
	_, _, err := store.CreateRound(context.Background(), newRecord(t, player, "k2", day1.Add(time.Second)))
	if !errors.Is(err, service.ErrActiveRoundExists) {
		t.Fatalf("err = %v, want ErrActiveRoundExists", err)
	}
	assertRoundCount(t, player, 1)
	assertIdempotencyKeys(t, player, 1)
}

func TestRulesHoldAcrossMidnight(t *testing.T) {
	ctx := context.Background()
	player := newPlayer()
	beforeMidnight := time.Date(2030, 1, 1, 23, 59, 59, 999_000_000, time.UTC)
	afterMidnight := beforeMidnight.Add(2 * time.Millisecond)
	if postgres.PartitionName(beforeMidnight) == postgres.PartitionName(afterMidnight) {
		t.Fatal("test setup: timestamps must fall into different partitions")
	}
	first := mustCreate(t, newRecord(t, player, "k1", beforeMidnight))

	replay, created, err := store.CreateRound(ctx, newRecord(t, player, "k1", afterMidnight))
	if err != nil || created || replay.ID != first.ID {
		t.Fatalf("same key after midnight: created=%v id=%s err=%v, want existing %s", created, replay.ID, err, first.ID)
	}
	if _, _, err := store.CreateRound(ctx, newRecord(t, player, "k2", afterMidnight)); !errors.Is(err, service.ErrActiveRoundExists) {
		t.Fatalf("new key after midnight: err = %v, want ErrActiveRoundExists", err)
	}
	assertRoundCount(t, player, 1)
}

func TestConcurrentCreateWithSameKeyCreatesOneRound(t *testing.T) {
	player := newPlayer()
	results := createConcurrently(t, 20, func(i int) service.Record {
		return newRecord(t, player, "same-key", day1)
	})
	ids := map[string]bool{}
	created := 0
	for _, r := range results {
		if r.err != nil {
			t.Fatalf("every call with the same key must succeed, got %v", r.err)
		}
		ids[r.rec.ID] = true
		if r.created {
			created++
		}
	}
	if len(ids) != 1 || created != 1 {
		t.Fatalf("distinct ids = %d, created = %d; want 1 and 1", len(ids), created)
	}
	assertRoundCount(t, player, 1)
}

func TestConcurrentCreateWithDifferentKeysCreatesOneRound(t *testing.T) {
	player := newPlayer()
	results := createConcurrently(t, 20, func(i int) service.Record {
		return newRecord(t, player, fmt.Sprintf("key-%d", i), day1)
	})
	succeeded, rejected := 0, 0
	for _, r := range results {
		switch {
		case r.err == nil && r.created:
			succeeded++
		case errors.Is(r.err, service.ErrActiveRoundExists):
			rejected++
		default:
			t.Fatalf("unexpected result: created=%v err=%v", r.created, r.err)
		}
	}
	if succeeded != 1 || rejected != 19 {
		t.Fatalf("succeeded = %d, rejected = %d; want 1 and 19", succeeded, rejected)
	}
	assertRoundCount(t, player, 1)
	assertIdempotencyKeys(t, player, 1)
}

func TestUpdateRoundIsCompareAndSwap(t *testing.T) {
	ctx := context.Background()
	prev := mustCreate(t, newRecord(t, newPlayer(), "k1", day1))
	next := prev
	next.WalletStatus = service.Debited

	var wg sync.WaitGroup
	results := make([]error, 10)
	for i := range results {
		wg.Go(func() {
			_, results[i] = store.UpdateRound(ctx, prev, next)
		})
	}
	wg.Wait()

	ok := 0
	for _, err := range results {
		switch {
		case err == nil:
			ok++
		case !errors.Is(err, service.ErrConflict):
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if ok != 1 {
		t.Fatalf("successful updates = %d, want 1", ok)
	}
	got, err := store.GetRound(ctx, prev.PlayerID, prev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != 1 || got.WalletStatus != service.Debited {
		t.Fatalf("version = %d status = %s, want 1 DEBITED", got.Version, got.WalletStatus)
	}
}

func TestSettledRoundReleasesActiveSlot(t *testing.T) {
	ctx := context.Background()
	player := newPlayer()
	rec := mustCreate(t, newRecord(t, player, "k1", day1))
	rec = mustUpdate(t, rec, func(r *service.Record) { r.WalletStatus = service.Debited })
	rec = mustUpdate(t, rec, func(r *service.Record) { r.Game = mustPick(t, r.Game, easyTrap0) })

	finished, err := store.GetRound(ctx, player, rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if finished.Game.Status != game.Lost || !slices.Equal(finished.Game.Picks, []int{easyTrap0}) || finished.Version != 2 {
		t.Fatalf("finished round = %+v", finished)
	}
	mustCreate(t, newRecord(t, player, "k2", day1.Add(time.Minute)))
}

func TestUnsettledRoundKeepsActiveSlot(t *testing.T) {
	ctx := context.Background()
	player := newPlayer()
	rec := mustCreate(t, newRecord(t, player, "k1", day1))
	rec = mustUpdate(t, rec, func(r *service.Record) { r.WalletStatus = service.Debited })
	rec = mustUpdate(t, rec, func(r *service.Record) { r.Game = mustPick(t, r.Game, 0) })
	mustUpdate(t, rec, func(r *service.Record) {
		g, err := r.Game.CashOut()
		if err != nil {
			t.Fatal(err)
		}
		r.Game, r.WalletStatus = g, service.CreditPending
	})
	if _, _, err := store.CreateRound(ctx, newRecord(t, player, "k2", day1.Add(time.Minute))); !errors.Is(err, service.ErrActiveRoundExists) {
		t.Fatalf("err = %v, want ErrActiveRoundExists while payout is pending", err)
	}
}

func TestGetRoundOfAnotherPlayerIsNotFound(t *testing.T) {
	rec := mustCreate(t, newRecord(t, newPlayer(), "k1", day1))
	if _, err := store.GetRound(context.Background(), newPlayer(), rec.ID); !errors.Is(err, service.ErrRoundNotFound) {
		t.Fatalf("err = %v, want ErrRoundNotFound", err)
	}
}

func TestMissingPartitionFailsWithoutSideEffects(t *testing.T) {
	player := newPlayer()
	noPartition := time.Date(2031, 6, 1, 0, 0, 0, 0, time.UTC)
	if _, _, err := store.CreateRound(context.Background(), newRecord(t, player, "k1", noPartition)); err == nil {
		t.Fatal("expected an error without a partition")
	}
	assertIdempotencyKeys(t, player, 0)
	mustCreate(t, newRecord(t, player, "k1", day1))
}

func TestCorruptedRowIsRejectedOnLoad(t *testing.T) {
	ctx := context.Background()
	rec := mustCreate(t, newRecord(t, newPlayer(), "k1", day1))
	_, err := db.Pool.Exec(ctx,
		`UPDATE rounds SET wallet_status = 'DEBITED', level = 1, picks = ARRAY[2]::smallint[]
		 WHERE id = $1::uuid AND created_at = $2`,
		rec.ID, rec.CreatedAt)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.GetRound(ctx, rec.PlayerID, rec.ID)
	if !errors.Is(err, service.ErrInvalidRecord) || !errors.Is(err, game.ErrInvalidRound) {
		t.Fatalf("err = %v, want ErrInvalidRecord wrapping game.ErrInvalidRound", err)
	}
}

func TestUpdateRejectsInconsistentWalletAndGameState(t *testing.T) {
	ctx := context.Background()
	player := newPlayer()
	prev := mustCreate(t, newRecord(t, player, "k1", day1))
	next := prev
	next.WalletStatus = service.Credited
	if _, err := store.UpdateRound(ctx, prev, next); !errors.Is(err, service.ErrInvalidRecord) {
		t.Fatalf("err = %v, want ErrInvalidRecord", err)
	}
	if _, _, err := store.CreateRound(ctx, newRecord(t, player, "k2", day1.Add(time.Minute))); !errors.Is(err, service.ErrActiveRoundExists) {
		t.Fatalf("active slot must stay taken, got %v", err)
	}
	got, err := store.GetRound(ctx, player, prev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.WalletStatus != service.DebitPending || got.Version != 0 {
		t.Fatalf("row changed: status=%s version=%d", got.WalletStatus, got.Version)
	}
}

func TestUpdateRejectsResumingFinishedRound(t *testing.T) {
	ctx := context.Background()
	player := newPlayer()
	active := mustCreate(t, newRecord(t, player, "k1", day1))
	active = mustUpdate(t, active, func(r *service.Record) { r.WalletStatus = service.Debited })
	lost := mustUpdate(t, active, func(r *service.Record) { r.Game = mustPick(t, r.Game, easyTrap0) })

	resumed := lost
	resumed.Game = active.Game
	if _, err := store.UpdateRound(ctx, lost, resumed); !errors.Is(err, service.ErrInvalidTransition) {
		t.Fatalf("err = %v, want ErrInvalidTransition", err)
	}
	got, err := store.GetRound(ctx, player, lost.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Game.Status != game.Lost || got.Version != lost.Version {
		t.Fatalf("row changed: %+v", got)
	}
}

func TestUpdateWithStalePreviousStateIsConflict(t *testing.T) {
	ctx := context.Background()
	rec := mustCreate(t, newRecord(t, newPlayer(), "k1", day1))
	debited := mustUpdate(t, rec, func(r *service.Record) { r.WalletStatus = service.Debited })

	forged := rec
	forged.Version = debited.Version
	next := forged
	next.WalletStatus = service.DebitRejected
	if _, err := store.UpdateRound(ctx, forged, next); !errors.Is(err, service.ErrConflict) {
		t.Fatalf("err = %v, want ErrConflict", err)
	}
}

func TestCreateRejectsInvalidRecord(t *testing.T) {
	player := newPlayer()
	rec := newRecord(t, player, "k1", day1)
	rec.WalletStatus = service.Credited
	if _, _, err := store.CreateRound(context.Background(), rec); !errors.Is(err, service.ErrInvalidRecord) {
		t.Fatalf("err = %v, want ErrInvalidRecord", err)
	}
	assertIdempotencyKeys(t, player, 0)
}

func TestCreateRejectsRoundThatIsNotNew(t *testing.T) {
	player := newPlayer()
	debited := newRecord(t, player, "k1", day1)
	debited.WalletStatus = service.Debited
	versioned := newRecord(t, player, "k2", day1)
	versioned.Version = 1
	for name, rec := range map[string]service.Record{"already debited": debited, "version 1": versioned} {
		if _, _, err := store.CreateRound(context.Background(), rec); !errors.Is(err, service.ErrInvalidRecord) {
			t.Fatalf("%s: err = %v, want ErrInvalidRecord", name, err)
		}
	}
	assertIdempotencyKeys(t, player, 0)
}

func TestDatabaseRejectsInconsistentStatesDirectly(t *testing.T) {
	ctx := context.Background()
	rec := mustCreate(t, newRecord(t, newPlayer(), "k1", day1))
	updates := map[string]string{
		"credited while active":     `UPDATE rounds SET wallet_status = 'CREDITED' WHERE id = $1::uuid AND created_at = $2`,
		"pending debit with picks":  `UPDATE rounds SET level = 1, picks = ARRAY[0]::smallint[] WHERE id = $1::uuid AND created_at = $2`,
		"payout while active":       `UPDATE rounds SET wallet_status = 'DEBITED', payout_cents = 100 WHERE id = $1::uuid AND created_at = $2`,
		"cashed out without payout": `UPDATE rounds SET wallet_status = 'CREDITED', game_status = 'CASHED_OUT' WHERE id = $1::uuid AND created_at = $2`,
	}
	for name, sql := range updates {
		t.Run(name, func(t *testing.T) {
			_, err := db.Pool.Exec(ctx, sql, rec.ID, rec.CreatedAt)
			if err == nil || !strings.Contains(err.Error(), "check constraint") {
				t.Fatalf("err = %v, want check constraint violation", err)
			}
		})
	}
}

func mustUpdate(t *testing.T, prev service.Record, change func(r *service.Record)) service.Record {
	t.Helper()
	next := prev
	next.Game.Picks = slices.Clone(prev.Game.Picks)
	change(&next)
	stored, err := store.UpdateRound(context.Background(), prev, next)
	if err != nil {
		t.Fatal(err)
	}
	return stored
}

func mustPick(t *testing.T, g game.Round, tile int) game.Round {
	t.Helper()
	next, err := g.Pick(tile)
	if err != nil {
		t.Fatal(err)
	}
	return next
}

type createResult struct {
	rec     service.Record
	created bool
	err     error
}

func createConcurrently(t *testing.T, n int, build func(i int) service.Record) []createResult {
	t.Helper()
	ctx := context.Background()
	records := make([]service.Record, n)
	for i := range records {
		records[i] = build(i)
	}
	results := make([]createResult, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range records {
		wg.Go(func() {
			<-start
			rec, created, err := store.CreateRound(ctx, records[i])
			results[i] = createResult{rec: rec, created: created, err: err}
		})
	}
	close(start)
	wg.Wait()
	return results
}

func assertRoundCount(t *testing.T, player string, want int) {
	t.Helper()
	var got int
	if err := db.Pool.QueryRow(context.Background(),
		`SELECT count(*) FROM rounds WHERE player_id = $1`, player).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("rounds for player = %d, want %d", got, want)
	}
}

func assertIdempotencyKeys(t *testing.T, player string, want int) {
	t.Helper()
	var got int
	if err := db.Pool.QueryRow(context.Background(),
		`SELECT count(*) FROM round_idempotency WHERE player_id = $1`, player).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("idempotency keys for player = %d, want %d", got, want)
	}
}
