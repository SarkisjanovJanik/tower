package game

import (
	"errors"
	"testing"
)

func TestParseDifficulty(t *testing.T) {
	cases := map[string]int{"EASY": 4, "MEDIUM": 3, "HARD": 2}
	for in, tiles := range cases {
		d, err := ParseDifficulty(in)
		if err != nil {
			t.Fatalf("ParseDifficulty(%q) = %v", in, err)
		}
		if d.Tiles() != tiles {
			t.Fatalf("%s.Tiles() = %d, want %d", d, d.Tiles(), tiles)
		}
	}
	for _, in := range []string{"", "easy", "Easy", "EXPERT", " EASY"} {
		if _, err := ParseDifficulty(in); !errors.Is(err, ErrInvalidDifficulty) {
			t.Fatalf("ParseDifficulty(%q) = %v, want ErrInvalidDifficulty", in, err)
		}
	}
}
