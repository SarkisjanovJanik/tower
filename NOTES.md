# NOTES

## 6. AI

Tools: Claude Code for writing code and tests. I reviewed every package myself, and nothing was
kept without checking it against the task, by hand calculation or by a test. Cases where the AI was wrong:

1. **A lost round could be paid out.** The AI presented `game.Round.Validate()` as checking all
   invariants, but it only checked the structure (level range, number of picks, payout formula).
   A stored row `ACTIVE, level=1, picks=[2]` for the EASY README vector (first trap is tile 2)
   passed, and `CashOut()` would then pay a round the player had already lost. Noticed in
   my review with exactly this counterexample. Fix: `Validate` replays the picks against the
   traps derived from the seeds (every cleared level must be safe, a LOST round must end on the
   trap); tests cover forged histories.

## Assumptions

- Difficulty is accepted only as exact `EASY`, `MEDIUM`, `HARD`; amounts need exactly two decimals.
- Game math is fixed in code, not configuration: provably fair verification and certification
  depend on it; a different RTP would be a new, versioned math.
- Trap positions are never stored in the round; they are recomputed from the seeds.
