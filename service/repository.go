package service

import (
	"context"
	"errors"
)

var (
	ErrRoundNotFound     = errors.New("service: round not found")
	ErrActiveRoundExists = errors.New("service: player already has an active round")
	ErrConflict          = errors.New("service: round was changed concurrently")
	ErrInvalidRecord     = errors.New("service: invalid round record")
	ErrInvalidTransition = errors.New("service: invalid round transition")
)

type Repository interface {
	CreateRound(ctx context.Context, rec Record) (stored Record, created bool, err error)
	GetRound(ctx context.Context, playerID, roundID string) (Record, error)
	UpdateRound(ctx context.Context, prev, next Record) (Record, error)
}
