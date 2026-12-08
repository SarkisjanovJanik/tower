package game

import "errors"

type Difficulty string

const (
	Easy   Difficulty = "EASY"
	Medium Difficulty = "MEDIUM"
	Hard   Difficulty = "HARD"
)

var ErrInvalidDifficulty = errors.New("game: difficulty must be EASY, MEDIUM or HARD")

func ParseDifficulty(s string) (Difficulty, error) {
	d := Difficulty(s)
	if d.Tiles() == 0 {
		return "", ErrInvalidDifficulty
	}
	return d, nil
}

func (d Difficulty) Tiles() int {
	switch d {
	case Easy:
		return 4
	case Medium:
		return 3
	case Hard:
		return 2
	default:
		return 0
	}
}
