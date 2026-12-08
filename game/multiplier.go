package game

import (
	"errors"
	"fmt"
)

const (
	Levels        = 10
	rtpHundredths = 97
)

type Multiplier int64

var ErrInvalidLevel = errors.New("game: level must be in [1, 10]")

var multipliers = map[Difficulty][Levels + 1]Multiplier{
	Easy:   buildMultipliers(Easy.Tiles()),
	Medium: buildMultipliers(Medium.Tiles()),
	Hard:   buildMultipliers(Hard.Tiles()),
}

func buildMultipliers(tiles int) [Levels + 1]Multiplier {
	var table [Levels + 1]Multiplier
	num, den := int64(1), int64(1)
	for k := 1; k <= Levels; k++ {
		num *= int64(tiles)
		den *= int64(tiles - 1)
		table[k] = Multiplier(rtpHundredths * num / den)
	}
	return table
}

func MultiplierAt(d Difficulty, level int) (Multiplier, error) {
	table, ok := multipliers[d]
	if !ok {
		return 0, ErrInvalidDifficulty
	}
	if level < 1 || level > Levels {
		return 0, ErrInvalidLevel
	}
	return table[level], nil
}

func (m Multiplier) String() string {
	return fmt.Sprintf("%d.%02d", m/100, m%100)
}
