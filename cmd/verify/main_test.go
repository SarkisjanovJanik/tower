package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestRunPrintsReadmeVectors(t *testing.T) {
	cases := []struct {
		args []string
		want string
	}{
		{
			[]string{"--server-seed", "a3f1c2e4b5d6978812345678abcdef0123456789abcdef0123456789abcdef01", "--client-seed", "player-seed-1", "--difficulty", "EASY"},
			"[2,1,1,3,2,1,0,0,2,1]\n",
		},
		{
			[]string{"--server-seed", "a3f1c2e4b5d6978812345678abcdef0123456789abcdef0123456789abcdef01", "--client-seed", "player-seed-1", "--difficulty", "HARD"},
			"[0,1,1,1,0,1,0,0,0,1]\n",
		},
		{
			[]string{"--server-seed", "0000000000000000000000000000000000000000000000000000000000000000", "--client-seed", "x", "--difficulty", "MEDIUM"},
			"[0,2,1,1,0,2,2,1,2,1]\n",
		},
	}
	for _, c := range cases {
		var stdout, stderr bytes.Buffer
		if code := run(c.args, &stdout, &stderr); code != 0 {
			t.Fatalf("exit code %d, stderr: %s", code, stderr.String())
		}
		if stdout.String() != c.want {
			t.Fatalf("stdout = %q, want %q", stdout.String(), c.want)
		}
	}
}

func TestRunRejectsInvalidInput(t *testing.T) {
	good := "0000000000000000000000000000000000000000000000000000000000000000"
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"bad difficulty", []string{"--server-seed", good, "--client-seed", "x", "--difficulty", "easy"}, "difficulty"},
		{"missing difficulty", []string{"--server-seed", good, "--client-seed", "x"}, "difficulty"},
		{"bad server seed", []string{"--server-seed", "XYZ", "--client-seed", "x", "--difficulty", "EASY"}, "server seed"},
		{"bad client seed", []string{"--server-seed", good, "--client-seed", "a b", "--difficulty", "EASY"}, "client seed"},
		{"unknown flag", []string{"--seed", good}, "flag provided but not defined"},
		{"extra argument", []string{"--server-seed", good, "--client-seed", "x", "--difficulty", "EASY", "extra"}, "unexpected arguments"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := run(c.args, &stdout, &stderr); code != 2 {
				t.Fatalf("exit code = %d, want 2", code)
			}
			if stdout.Len() != 0 {
				t.Fatalf("stdout must be empty on error, got %q", stdout.String())
			}
			if !strings.Contains(stderr.String(), c.want) {
				t.Fatalf("stderr %q does not mention %q", stderr.String(), c.want)
			}
		})
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) {
	return 0, errors.New("disk full")
}

func TestRunReportsWriteError(t *testing.T) {
	args := []string{"--server-seed", "0000000000000000000000000000000000000000000000000000000000000000", "--client-seed", "x", "--difficulty", "MEDIUM"}
	var stderr bytes.Buffer
	if code := run(args, failingWriter{}, &stderr); code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "disk full") {
		t.Fatalf("stderr %q does not mention the write error", stderr.String())
	}
}
