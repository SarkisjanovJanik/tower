package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/SarkisjanovJanik/tower/fair"
	"github.com/SarkisjanovJanik/tower/game"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	fs.SetOutput(stderr)
	serverSeed := fs.String("server-seed", "", "revealed server seed, 64 lowercase hex characters")
	clientSeed := fs.String("client-seed", "", "client seed used in the round")
	difficulty := fs.String("difficulty", "", "EASY, MEDIUM or HARD")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "verify: unexpected arguments: %v\n", fs.Args())
		return 2
	}

	d, err := game.ParseDifficulty(*difficulty)
	if err != nil {
		fmt.Fprintf(stderr, "verify: %v\n", err)
		return 2
	}
	traps, err := fair.TrapPositions(*serverSeed, *clientSeed, d.Tiles(), game.Levels)
	if err != nil {
		fmt.Fprintf(stderr, "verify: %v\n", err)
		return 2
	}
	if _, err := fmt.Fprintln(stdout, formatTraps(traps)); err != nil {
		fmt.Fprintf(stderr, "verify: write output: %v\n", err)
		return 1
	}
	return 0
}

func formatTraps(traps []int) string {
	parts := make([]string, len(traps))
	for i, trap := range traps {
		parts[i] = strconv.Itoa(trap)
	}
	return "[" + strings.Join(parts, ",") + "]"
}
