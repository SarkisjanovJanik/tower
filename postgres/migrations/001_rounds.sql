CREATE TABLE IF NOT EXISTS rounds (
    id              uuid        NOT NULL,
    created_at      timestamptz NOT NULL,
    player_id       text        NOT NULL,
    idempotency_key text        NOT NULL,
    difficulty      text        NOT NULL CHECK (difficulty IN ('EASY', 'MEDIUM', 'HARD')),
    bet_cents       bigint      NOT NULL CHECK (bet_cents BETWEEN 10 AND 100000),
    server_seed     text        NOT NULL,
    client_seed     text        NOT NULL,
    level           smallint    NOT NULL CHECK (level BETWEEN 0 AND 10),
    picks           smallint[]  NOT NULL,
    game_status     text        NOT NULL CHECK (game_status IN ('ACTIVE', 'LOST', 'CASHED_OUT')),
    payout_cents    bigint      NOT NULL CHECK (payout_cents >= 0),
    wallet_status   text        NOT NULL CHECK (wallet_status IN ('DEBIT_PENDING', 'DEBITED', 'DEBIT_REJECTED', 'CREDIT_PENDING', 'CREDITED')),
    version         bigint      NOT NULL,
    updated_at      timestamptz NOT NULL,
    PRIMARY KEY (id, created_at),
    CONSTRAINT rounds_wallet_game_consistent CHECK (
        (wallet_status IN ('DEBIT_PENDING', 'DEBIT_REJECTED')
            AND game_status = 'ACTIVE' AND level = 0 AND cardinality(picks) = 0)
        OR (wallet_status = 'DEBITED' AND game_status IN ('ACTIVE', 'LOST'))
        OR (wallet_status IN ('CREDIT_PENDING', 'CREDITED') AND game_status = 'CASHED_OUT')
    ),
    CONSTRAINT rounds_payout_only_when_cashed_out CHECK (
        (game_status = 'CASHED_OUT') = (payout_cents > 0)
    )
) PARTITION BY RANGE (created_at);

CREATE INDEX IF NOT EXISTS rounds_player_history_idx
    ON rounds (player_id, created_at DESC, id DESC);

CREATE INDEX IF NOT EXISTS rounds_wallet_pending_idx
    ON rounds (created_at)
    WHERE wallet_status IN ('DEBIT_PENDING', 'CREDIT_PENDING');

CREATE TABLE IF NOT EXISTS round_idempotency (
    player_id        text        NOT NULL,
    idempotency_key  text        NOT NULL,
    round_id         uuid        NOT NULL,
    round_created_at timestamptz NOT NULL,
    PRIMARY KEY (player_id, idempotency_key)
);

CREATE INDEX IF NOT EXISTS round_idempotency_created_idx
    ON round_idempotency (round_created_at);

CREATE INDEX IF NOT EXISTS round_idempotency_round_idx
    ON round_idempotency (player_id, round_id) INCLUDE (round_created_at);

CREATE TABLE IF NOT EXISTS active_rounds (
    player_id        text        PRIMARY KEY,
    round_id         uuid        NOT NULL,
    round_created_at timestamptz NOT NULL
);
