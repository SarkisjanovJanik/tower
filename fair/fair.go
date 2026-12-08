package fair

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strconv"
)

const serverSeedBytes = 32

var (
	ErrInvalidServerSeed = errors.New("fair: server seed must be 64 lowercase hex characters")
	ErrInvalidClientSeed = errors.New("fair: client seed must match ^[A-Za-z0-9_-]{1,64}$")
	ErrInvalidTiles      = errors.New("fair: tiles must be in [2, 2^32]")
	ErrInvalidLevels     = errors.New("fair: levels must be positive")
)

var (
	serverSeedRe = regexp.MustCompile(`^[0-9a-f]{64}$`)
	clientSeedRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

func NewServerSeed() (string, error) {
	b := make([]byte, serverSeedBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("fair: generate server seed: %w", err)
	}
	return hex.EncodeToString(b), nil
}

func HashServerSeed(serverSeed string) string {
	sum := sha256.Sum256([]byte(serverSeed))
	return hex.EncodeToString(sum[:])
}

func ValidateServerSeed(s string) error {
	if !serverSeedRe.MatchString(s) {
		return ErrInvalidServerSeed
	}
	return nil
}

func ValidateClientSeed(s string) error {
	if !clientSeedRe.MatchString(s) {
		return ErrInvalidClientSeed
	}
	return nil
}

func TrapPositions(serverSeed, clientSeed string, tiles, levels int) ([]int, error) {
	if err := ValidateServerSeed(serverSeed); err != nil {
		return nil, err
	}
	if err := ValidateClientSeed(clientSeed); err != nil {
		return nil, err
	}
	if tiles < 2 || uint64(tiles) > 1<<32 {
		return nil, ErrInvalidTiles
	}
	if levels < 1 {
		return nil, ErrInvalidLevels
	}
	traps := make([]int, levels)
	for level := range traps {
		traps[level] = trapPosition(serverSeed, clientSeed, level, uint64(tiles))
	}
	return traps, nil
}

func trapPosition(serverSeed, clientSeed string, level int, n uint64) int {
	prefix := clientSeed + ":" + strconv.Itoa(level) + ":"
	for j := 0; ; j++ {
		mac := hmac.New(sha256.New, []byte(serverSeed))
		mac.Write([]byte(prefix + strconv.Itoa(j)))
		if trap, ok := pickFromDigest(mac.Sum(nil), n); ok {
			return trap
		}
	}
}

func pickFromDigest(digest []byte, n uint64) (int, bool) {
	limit := (uint64(1) << 32) - (uint64(1)<<32)%n
	for i := 0; i+4 <= len(digest); i += 4 {
		x := uint64(binary.BigEndian.Uint32(digest[i : i+4]))
		if x < limit {
			return int(x % n), true
		}
	}
	return 0, false
}
