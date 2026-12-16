package diskspace

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestReserve(t *testing.T) {
	if got := reserve(1000); got != 100 {
		t.Fatalf("reserve(1000) = %d", got)
	}
	if got := reserve(1 << 40); got != maxReserve {
		t.Fatalf("reserve(1TB) = %d", got)
	}
}

func TestWaitResumesWhenSpaceIsFreed(t *testing.T) {
	calls := 0
	err := wait(context.Background(), func() bool { calls++; return calls < 3 }, time.Second, time.Millisecond)
	if err != nil || calls != 3 {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
}

func TestWaitTimesOutAsNoSpace(t *testing.T) {
	err := wait(context.Background(), func() bool { return true }, 5*time.Millisecond, time.Millisecond)
	if !IsNoSpace(err) {
		t.Fatalf("err=%v", err)
	}
}

func TestIsNoSpaceReadsToolMessages(t *testing.T) {
	err := errors.New("pdftoppm error: exit status 1 (Internal Error: Output file write error --- out of disk space?)")
	if !IsNoSpace(err) {
		t.Fatal("no reconoció el mensaje de pdftoppm")
	}
}
