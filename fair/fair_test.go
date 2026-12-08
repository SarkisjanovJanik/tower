package fair

import (
	"bytes"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestVectors(t *testing.T) {
	cases := []struct {
		name       string
		serverSeed string
		clientSeed string
		tiles      int
		hash       string
		traps      []int
	}{
		{
			name:       "EASY",
			serverSeed: "a3f1c2e4b5d6978812345678abcdef0123456789abcdef0123456789abcdef01",
			clientSeed: "player-seed-1",
			tiles:      4,
			hash:       "b5512ce98870ccda63ee4717e7971959167017290d9c5efe05c6f7057b996a3c",
			traps:      []int{2, 1, 1, 3, 2, 1, 0, 0, 2, 1},
		},
		{
			name:       "HARD",
			serverSeed: "a3f1c2e4b5d6978812345678abcdef0123456789abcdef0123456789abcdef01",
			clientSeed: "player-seed-1",
			tiles:      2,
			hash:       "b5512ce98870ccda63ee4717e7971959167017290d9c5efe05c6f7057b996a3c",
			traps:      []int{0, 1, 1, 1, 0, 1, 0, 0, 0, 1},
		},
		{
			name:       "MEDIUM",
			serverSeed: "0000000000000000000000000000000000000000000000000000000000000000",
			clientSeed: "x",
			tiles:      3,
			hash:       "60e05bd1b195af2f94112fa7197a5c88289058840ce7c6df9693756bc6250f55",
			traps:      []int{0, 2, 1, 1, 0, 2, 2, 1, 2, 1},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := HashServerSeed(c.serverSeed); got != c.hash {
				t.Fatalf("hash = %s, want %s", got, c.hash)
			}
			got, err := TrapPositions(c.serverSeed, c.clientSeed, c.tiles, 10)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, c.traps) {
				t.Fatalf("traps = %v, want %v", got, c.traps)
			}
		})
	}
}

func TestNewServerSeed(t *testing.T) {
	a, err := NewServerSeed()
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewServerSeed()
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateServerSeed(a); err != nil {
		t.Fatalf("generated seed %q is invalid: %v", a, err)
	}
	if a == b {
		t.Fatal("two generated seeds are equal")
	}
}

func TestValidateServerSeed(t *testing.T) {
	bad := []string{
		"",
		strings.Repeat("a", 63),
		strings.Repeat("a", 65),
		strings.Repeat("A", 64),
		strings.Repeat("g", 64),
	}
	for _, s := range bad {
		if err := ValidateServerSeed(s); !errors.Is(err, ErrInvalidServerSeed) {
			t.Fatalf("ValidateServerSeed(%q) = %v, want ErrInvalidServerSeed", s, err)
		}
	}
}

func TestValidateClientSeed(t *testing.T) {
	ok := []string{"x", "player-seed-1", "A_b-9", strings.Repeat("z", 64)}
	for _, s := range ok {
		if err := ValidateClientSeed(s); err != nil {
			t.Fatalf("ValidateClientSeed(%q) = %v, want nil", s, err)
		}
	}
	bad := []string{"", strings.Repeat("z", 65), "a b", "a:b", "ä", "a\n", "a.b"}
	for _, s := range bad {
		if err := ValidateClientSeed(s); !errors.Is(err, ErrInvalidClientSeed) {
			t.Fatalf("ValidateClientSeed(%q) = %v, want ErrInvalidClientSeed", s, err)
		}
	}
}

func TestTrapPositionInRange(t *testing.T) {
	for _, tiles := range []int{2, 3, 4} {
		for i := 0; i < 200; i++ {
			seed := HashServerSeed(strconv.Itoa(i))
			traps, err := TrapPositions(seed, "range-check", tiles, 10)
			if err != nil {
				t.Fatal(err)
			}
			for level, trap := range traps {
				if trap < 0 || trap >= tiles {
					t.Fatalf("tiles=%d level=%d trap=%d out of range", tiles, level, trap)
				}
			}
		}
	}
}

func TestTrapPositionsRejectsInvalidInput(t *testing.T) {
	good := strings.Repeat("0", 64)
	cases := []struct {
		name       string
		serverSeed string
		clientSeed string
		tiles      int
		levels     int
		want       error
	}{
		{"bad server seed", "abc", "x", 4, 10, ErrInvalidServerSeed},
		{"bad client seed", good, "a b", 4, 10, ErrInvalidClientSeed},
		{"empty client seed", good, "", 4, 10, ErrInvalidClientSeed},
		{"tiles 1", good, "x", 1, 10, ErrInvalidTiles},
		{"tiles 0", good, "x", 0, 10, ErrInvalidTiles},
		{"tiles negative", good, "x", -1, 10, ErrInvalidTiles},
		{"levels 0", good, "x", 4, 0, ErrInvalidLevels},
		{"levels negative", good, "x", 4, -1, ErrInvalidLevels},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			traps, err := TrapPositions(c.serverSeed, c.clientSeed, c.tiles, c.levels)
			if !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
			if traps != nil {
				t.Fatalf("traps = %v, want nil on error", traps)
			}
		})
	}
}

func TestTrapPositionsTilesUpperBound(t *testing.T) {
	if strconv.IntSize < 64 {
		t.Skip("tiles above 2^31 do not fit into int on 32-bit platforms")
	}
	maxTiles := uint64(1) << 32
	seed := strings.Repeat("0", 64)

	traps, err := TrapPositions(seed, "x", int(maxTiles), 1)
	if err != nil {
		t.Fatalf("tiles=2^32: unexpected error %v", err)
	}
	if traps[0] < 0 || uint64(traps[0]) >= maxTiles {
		t.Fatalf("tiles=2^32: trap %d out of range", traps[0])
	}

	if _, err := TrapPositions(seed, "x", int(maxTiles+1), 1); !errors.Is(err, ErrInvalidTiles) {
		t.Fatalf("tiles=2^32+1: err = %v, want ErrInvalidTiles", err)
	}
}

func TestPickFromDigestRejection(t *testing.T) {
	rejected := []byte{0xFF, 0xFF, 0xFF, 0xFF}
	cases := []struct {
		name   string
		digest []byte
		n      uint64
		want   int
		wantOK bool
	}{
		{"first chunk accepted", []byte{0, 0, 0, 7, 0, 0, 0, 1}, 3, 1, true},
		{"rejected then accepted", append(slices.Clone(rejected), 0, 0, 0, 5), 3, 2, true},
		{"limit-1 accepted", []byte{0xFF, 0xFF, 0xFF, 0xFE}, 3, int(uint64(0xFFFFFFFE) % 3), true},
		{"all chunks rejected returns not ok", bytes.Repeat(rejected, 8), 3, 0, false},
		{"no rejection for power of two", bytes.Repeat(rejected, 8), 4, 3, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := pickFromDigest(c.digest, c.n)
			if ok != c.wantOK || got != c.want {
				t.Fatalf("pickFromDigest = (%d, %v), want (%d, %v)", got, ok, c.want, c.wantOK)
			}
		})
	}
}
