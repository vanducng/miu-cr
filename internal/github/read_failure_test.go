package github

import (
	stdctx "context"
	"errors"
	"io"
	"testing"
)

func TestReadFailurePrefersCancel(t *testing.T) {
	ctx, cancel := stdctx.WithCancel(stdctx.Background())
	cancel()
	if err := readFailure(ctx, io.ErrUnexpectedEOF); !errors.Is(err, stdctx.Canceled) {
		t.Fatalf("cancel during a read = %v", err)
	}
	if err := readFailure(stdctx.Background(), io.ErrUnexpectedEOF); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("a live read error = %v", err)
	}
}

func TestACitedSHAThatMissesNamesTheNearCommit(t *testing.T) {
	full := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	if got := nearCommitSHA("bbbbbbbx", []string{full}); got != full {
		t.Fatalf("near = %q", got)
	}
	if nearCommitSHA("ccccccc", []string{full}) != "" {
		t.Fatal("an unrelated prefix matched")
	}
}
