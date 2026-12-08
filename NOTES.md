# NOTES

## 2. Partitions

`rounds` is `PARTITION BY RANGE (created_at)`, one partition per UTC day, primary key
`(id, created_at)`. Unique constraints must include the partition key, so the global ones live in
non-partitioned tables: `round_idempotency (player_id, idempotency_key)` and
`active_rounds (player_id)`; both store `round_created_at` to address exactly one partition.

- **Create:** a daily job keeps 14 days ahead: `CREATE TABLE … (LIKE rounds INCLUDING ALL)`, then
  `ATTACH PARTITION`, which takes only `SHARE UPDATE EXCLUSIVE` on the parent, with `lock_timeout`.
  (Tests use `CREATE TABLE … PARTITION OF`, which takes `ACCESS EXCLUSIVE`.)
- **Drop:** after 90 days, `DETACH PARTITION … CONCURRENTLY`, then `DROP TABLE`; first check the
  partition has no `*_PENDING` rows. Old idempotency keys are deleted in batches by
  `round_created_at`.
- **Job did not run:** nothing happens while the 14-day runway lasts, the job catches up. When it
  runs out, inserts fail before any debit: no money moves, but the game is down. Alert below 7 days.
- **Default partition: no.** Rows would silently pile up in it, and attaching the real partition
  later has to scan it. A loud failure plus the alert is safer.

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

Partitions are scanned newest first with an index range scan and the scan stops after 50 rows;
`$2, $3` are the last row of the previous page.

## 5. RTP

Strategy "always cash out after k safe levels", bet **1.00**. Exact values are computed with
`big.Rat` (`game.ExactRTP`); percentages below are rounded to 4 decimals, exact fractions are
printed by `go test -v -run TestExactRTPTable ./game`.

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

`RTP(k) = p^k × floor(bet × m(k)) / bet`, `m(k) = floor_2(0.97 / p^k)`.

**Why not exactly 97%.** Every floor only removes money, so RTP ≤ 97% (tested for all
difficulties, levels and boundary bets).
- HARD: `0.97 × 2^k` always has at most two decimals, nothing is cut, RTP is exactly 97%.
- EASY / MEDIUM: `0.97 × (4/3)^k` and `0.97 × 1.5^k` have more decimals; flooring the
  multiplier cuts up to 0.01, i.e. a relative loss of up to `0.01 / m(k)`. It is largest for
  small k (EASY k=3: 2.2993 → 2.29) and shrinks as the multiplier grows.
- Small bets lose more: the payout is floored to cents again (EASY k=1, bet 0.10 pays 0.12, RTP
  90%). The table uses 1.00, where the second floor has no effect.

**Monte Carlo** (`TestMonteCarloRTPMatchesExact`) plays rounds through the engine for EASY k=1,
EASY k=2, MEDIUM k=1, HARD k=1. Tolerance ±2 pp = 5σ: one round has `sd = m·sqrt(q(1−q))`,
`q = p^k`, and `N = ceil((5·sd / 0.02)²)` rounds per case (19.5k–59k). Seeds are deterministic, so
it cannot fail randomly (with random seeds: ~6·10⁻⁷). It fails for a broken game, checked by
temporary mutations: traps drawn from n−1 tiles (RTP 73–85%), "cannot lose on level 0", inverted
trap condition (EASY 32%, MEDIUM 48%). The multiplier formula itself is checked against `big.Rat`.

## 6. AI

Tools: Claude Code for writing code and tests. I reviewed every package myself, and nothing was
kept without checking it against the task, by hand calculation or by a test. Cases where the AI was wrong:

1. **A lost round could be paid out.** The AI presented `game.Round.Validate()` as checking all
   invariants, but it only checked the structure (level range, number of picks, payout formula).
   A stored row `ACTIVE, level=1, picks=[2]` for the EASY README vector (first trap is tile 2)
   passed, and `CashOut()` would then pay a round the player had already lost. Noticed in
   my review with exactly this counterexample. Fix: `Validate` replays the picks against the
   traps derived from the seeds (every cleared level must be safe, a LOST round must end on the
   trap); tests cover forged histories, and the repository validates every row it reads or writes.

## 7. Skipped because of the time limit

- Partition maintenance job and the history query (described above, not implemented).
- Migration tool with a version table (goose); the embedded SQL is idempotent.

## Assumptions

- Difficulty is accepted only as exact `EASY`, `MEDIUM`, `HARD`; amounts need exactly two decimals.
- Game math is fixed in code, not configuration: provably fair verification and certification
  depend on it; a different RTP would be a new, versioned math.
- Trap positions are never stored in the round; they are recomputed from the seeds.
- `CASHED_OUT` is the game result; the payout is confirmed only when the wallet status is
  `CREDITED`.
