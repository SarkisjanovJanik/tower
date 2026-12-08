# NOTES

`make test` (= `go test -race -count=1 ./...`) runs everything; integration tests start
PostgreSQL 16 with Testcontainers, so only a running Docker is required. Verify a round:
`go run ./cmd/verify --server-seed <hex> --client-seed <s> --difficulty EASY`.

## 1. Rules 1–4

A round has two states: the game (`ACTIVE`, `LOST`, `CASHED_OUT`) and the money (`DEBIT_PENDING` →
`DEBITED` | `DEBIT_REJECTED`, `CREDIT_PENDING` → `CREDITED`). Wallet tx ids are deterministic:
`bet:<roundID>`, `win:<roundID>`.

1. **Idempotent start:** the key is the primary key of `round_idempotency`, inserted in the same
   transaction as the round; a repeat returns the stored round and debits with the same tx id.
2. **One active round:** primary key `player_id` in `active_rounds`, same transaction; the row is
   deleted only when the money is settled, so a pending payout also blocks a new round.
3. **One action, one payout:** every update is a CAS on `version`, checked by
   `ValidateTransition` (money only forward, game changes by one action). Of requests that read the
   same version one wins, the rest get `ErrConflict`; the payout has one tx id per round, so the
   wallet pays once. Without `expectedLevel` in `Pick`, a second click that reads the round after
   the first commit is a legitimate next move.
4. **Wallet timeouts:** the intent (`DEBIT_PENDING`, or `CREDIT_PENDING` with the payout) is
   committed before the wallet call; a timeout keeps it and returns `ErrWalletUnavailable`, and any
   retry repeats the call with the same tx id. `Rollback` is never used: it could overtake a debit
   still in flight.

## 2. Partitions

`rounds` is `PARTITION BY RANGE (created_at)`, one partition per UTC day, primary key
`(id, created_at)`. Unique constraints must include the partition key, so the global ones live in
non-partitioned tables: `round_idempotency (player_id, idempotency_key)` and
`active_rounds (player_id)`; both store `round_created_at` to address exactly one partition.

- **Create:** a daily job keeps 14 days ahead: `CREATE TABLE … (LIKE rounds INCLUDING ALL)`, then
  `ATTACH PARTITION`, which takes only `SHARE UPDATE EXCLUSIVE` on the parent, with `lock_timeout`.
  The pending index is on `created_at`, so ordinary picks are eligible for HOT updates when the
  page has room (production partitions could use `fillfactor = 80`); wallet-status transitions
  still update indexes.
  (Tests use `CREATE TABLE … PARTITION OF`, which takes `ACCESS EXCLUSIVE`.)
- **Drop:** after 90 days, `DETACH PARTITION … CONCURRENTLY`, then `DROP TABLE`. First check
  `active_rounds` for that day: unsettled rounds (abandoned `ACTIVE`, `*_PENDING`) and their keys
  are kept until settled. Other old idempotency keys are deleted in batches by `round_created_at`.
- **Job did not run:** nothing happens while the 14-day runway lasts, the job catches up. When it
  runs out, inserts fail before any debit: no money moves, but the game is down. Alert below 7 days.
- **Default partition: no.** Rows would silently pile up in it, and adding the real partition
  later has to scan and lock it. A loud failure plus the alert is safer.

## 3. Crash right after a successful Debit

The round is already committed as `DEBIT_PENDING`, so the money is taken and the round exists.
When the client retries `StartRound` with the same key, the service repeats the debit with the same
tx id; the wallet does not apply it twice, and the round becomes `DEBITED`. If the client never
retries, the round stays `DEBIT_PENDING`: a reconciler (not implemented) would read such rows from
the partial index on `*_PENDING` and repeat the same call.

## 4. History at 1.8 billion rows

Index `(player_id, created_at DESC, id DESC)` on every partition; keyset pagination, no `OFFSET`:

```sql
SELECT id, created_at, difficulty, bet_cents, game_status, payout_cents
FROM rounds
WHERE player_id = $1
  AND created_at >= now() - interval '90 days'
  AND (created_at, id) < ($2, $3)
ORDER BY created_at DESC, id DESC
LIMIT 50;
```

Partitions are scanned newest first with an index range scan and the scan stops after 50 rows.
`$2, $3` are the last row of the previous page; the first page omits that condition.

## 5. RTP

Strategy "cash out after k safe levels", bet 1.00, exact values from `game.ExactRTP` (`big.Rat`),
rounded to 4 decimals (`make rtp` prints exact fractions).

| k | EASY | MEDIUM | HARD |
|---|---|---|---|
| 1 | 96.7500% | 96.6667% | 97.0000% |
| 2 | 96.7500% | 96.8889% | 97.0000% |
| 3 | 96.6094% | 96.8889% | 97.0000% |
| 4 | 96.8203% | 96.9877% | 97.0000% |
| 5 | 96.8203% | 96.9218% | 97.0000% |
| 6 | 96.9983% | 96.9218% | 97.0000% |
| 7 | 96.9093% | 96.9803% | 97.0000% |
| 8 | 96.9093% | 96.9998% | 97.0000% |
| 9 | 96.9343% | 96.9998% | 97.0000% |
| 10 | 96.9719% | 96.9912% | 97.0000% |

`RTP(k) = p^k × floor_2(bet × m(k)) / bet`. Every floor only removes money, so RTP ≤ 97%.
HARD is exactly 97%: `0.97 × 2^k` has at most two decimals. On EASY and MEDIUM `0.97 / p^k` has
more decimals, and flooring the multiplier cuts up to 0.01 (most at small k). Small bets lose a
second time when the payout is floored to cents: EASY k=1 with bet 0.10 pays 0.12, RTP 90%.

**Monte Carlo** plays rounds through the engine for EASY k=1, k=2, MEDIUM k=1, HARD k=1. Tolerance
±2 pp is 5σ: `N = ceil((5·sd / 0.02)²)` rounds per case with `sd = m·sqrt(q(1−q))`, `q = p^k`.
Seeds are deterministic, so it never fails randomly. It fails for a broken game, checked by temporary
mutations (traps from n−1 tiles, no loss on level 0, inverted trap check): each moves EASY and
MEDIUM RTP by more than 10 pp.

## 6. AI

Tools: Claude Code for code and tests. I reviewed every package and checked each result against
the task, by hand calculation or by a test. Two cases where the AI was wrong:

1. **A lost round could be paid out.** `game.Round.Validate()` was presented as checking all
   invariants, but it checked only the structure. A stored `ACTIVE, level=1, picks=[2]` for the
   EASY README vector (first trap is tile 2) passed, and `CashOut()` would pay a lost round.
   Noticed in my review with this counterexample. Fix: `Validate` replays the picks against the
   traps from the seeds; the repository validates every row it reads or writes.
2. **Two actions from one read version.** While confirming a pending debit inside `Pick`, a CAS
   conflict made `settle()` re-read the round and accept it if only the wallet status matched. Two
   Picks that both read `DEBIT_PENDING` could then both succeed: the second re-read the state the
   first had already moved and made another move. Noticed in my review by walking through the
   interleaving. Fix: the re-read round is accepted only if the game is unchanged, otherwise
   `ErrConflict`; a test holds 20 Picks until all read the same version (old code: 2–3 actions).

## 7. Skipped because of the time limit

- Partition maintenance job and the history query (described above, not implemented).
- Migration tool with a version table (goose); the embedded SQL is idempotent.
- Reconciler for `*_PENDING` rows, expiry of abandoned active rounds, wallet call timeouts and
  retries, `expectedLevel` in `Pick`.
- A wallet that keeps failing leaves the round `DEBIT_PENDING` or `CREDIT_PENDING` and blocks the
  player; closing it safely needs a wallet status lookup by tx id, which the interface lacks.
- If the caller cancels the context right after the wallet answered, the confirmation is not
  written and the round stays `*_PENDING` until a retry; it should be written without the cancel.

## Assumptions

- Difficulty is accepted only as exact `EASY`, `MEDIUM`, `HARD`; amounts need exactly two decimals.
- Game math is fixed in code, not configuration: provably fair verification and certification
  depend on it; a different RTP would be a new, versioned math.
- Trap positions are never stored in the round; they are recomputed from the seeds.
- `CASHED_OUT` is the game result; the payout is confirmed only when the wallet status is
  `CREDITED` (`PayoutPending` in the public round).
- A round waiting for its debit is shown as `PENDING`. `ErrInsufficientFunds` is final for that
  tx id: the wallet will not apply the same debit later.
