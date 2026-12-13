package executil

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestLimitedRunnerBoundsStdoutAndStderr(t *testing.T) {
	// Stdout overflow kills process and returns ErrOutputTooLarge.
	r := LimitedRunner{MaxStdout: 128}
	_, _, err := r.Output(context.Background(), "sh", "-c", "dd if=/dev/zero bs=1024 count=4 2>/dev/null | tr '\\0' 'A'")
	if !errors.Is(err, ErrOutputTooLarge) {
		t.Fatalf("Output err = %v, want ErrOutputTooLarge", err)
	}

	// Stderr overflow is capped without failing a zero exit.
	r2 := LimitedRunner{MaxStdout: 4096, MaxStderr: 64}
	_, stderr, err := r2.Output(context.Background(), "sh", "-c", "printf 'A%.0s' $(seq 1 200) >&2")
	if err != nil {
		t.Fatalf("Output stderr-cap err = %v", err)
	}
	if len(stderr) != 64 {
		t.Fatalf("len(stderr) = %d, want 64", len(stderr))
	}
}

func TestLimitedRunnerDefaultTimeout(t *testing.T) {
	if _, err := exec.LookPath("sleep"); err != nil {
		t.Skip("sleep binary not found")
	}

	r := LimitedRunner{DefaultTimeout: 60 * time.Millisecond}
	start := time.Now()
	_, _, err := r.Output(context.Background(), "sleep", "2")
	if err == nil {
		t.Fatal("expected timeout error from sleep 2")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("took %v; default timeout should cancel well under 1s", elapsed)
	}
}

func TestFormatCommandErrorWrapsAndRedactsURLs(t *testing.T) {
	sentinel := errors.New("resolve failed")
	cause := ErrOutputTooLarge
	stderr := []byte("ERROR: failed fetching https://rr1---sn.googlevideo.com/videoplayback?expire=12345&sig=secret_token")

	err := FormatCommandError("yt-dlp resolve", "abc123", sentinel, cause, stderr)
	if !errors.Is(err, sentinel) {
		t.Fatalf("errors.Is(err, sentinel) = false: %v", err)
	}
	if !errors.Is(err, ErrOutputTooLarge) {
		t.Fatalf("errors.Is(err, ErrOutputTooLarge) = false: %v", err)
	}
	got := err.Error()
	if strings.Contains(got, "secret_token") || strings.Contains(got, "expire=12345") {
		t.Fatalf("query secret leaked in formatted error: %s", got)
	}
	if !strings.Contains(got, "https://rr1---sn.googlevideo.com/videoplayback?[REDACTED]") {
		t.Fatalf("expected redacted URL in error, got: %s", got)
	}
}
