// Package executil runs external commands with bounded stdout/stderr, default
// context timeouts, error wrapping, and URL query redaction.
package executil

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

const (
	// DefaultMaxStdout caps captured stdout when MaxStdout <= 0.
	DefaultMaxStdout int64 = 256 << 10
	// DefaultMaxStderr caps captured stderr when MaxStderr <= 0.
	DefaultMaxStderr = 64 << 10

	maxErrorStderrLen = 1000
)

// ErrOutputTooLarge is returned when a subprocess exceeds MaxStdout bytes.
var ErrOutputTooLarge = errors.New("command output exceeded size limit")

// Runner executes an external command and returns stdout, stderr, and error.
type Runner interface {
	Output(ctx context.Context, name string, args ...string) (stdout, stderr []byte, err error)
}

// LimitedRunner runs subprocesses with bounded stdout/stderr and an optional
// default timeout applied when ctx carries no deadline.
type LimitedRunner struct {
	MaxStdout      int64
	MaxStderr      int
	DefaultTimeout time.Duration
}

// Output runs name with args, enforcing stdout/stderr caps and DefaultTimeout.
func (r LimitedRunner) Output(ctx context.Context, name string, args ...string) ([]byte, []byte, error) {
	maxStdout := r.MaxStdout
	if maxStdout <= 0 {
		maxStdout = DefaultMaxStdout
	}
	maxStderr := r.MaxStderr
	if maxStderr <= 0 {
		maxStderr = DefaultMaxStderr
	}

	if r.DefaultTimeout > 0 {
		if _, hasDeadline := ctx.Deadline(); !hasDeadline {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, r.DefaultTimeout)
			defer cancel()
		}
	}

	cmd := exec.CommandContext(ctx, name, args...)
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, err
	}
	stderr := &CappedBuffer{Max: maxStderr}
	cmd.Stderr = stderr

	if err := cmd.Start(); err != nil {
		_ = stdoutPipe.Close()
		return nil, nil, err
	}

	stdout, readErr := io.ReadAll(io.LimitReader(stdoutPipe, maxStdout+1))
	if int64(len(stdout)) > maxStdout {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
		return nil, stderr.Bytes(), fmt.Errorf("%w (%d bytes)", ErrOutputTooLarge, maxStdout)
	}

	waitErr := cmd.Wait()
	if readErr != nil {
		return stdout, stderr.Bytes(), readErr
	}
	return stdout, stderr.Bytes(), waitErr
}

// CappedBuffer implements io.Writer, retaining at most Max bytes and silently
// discarding the tail without returning a write error.
type CappedBuffer struct {
	Max int
	buf bytes.Buffer
}

// Write appends up to the remaining capacity in b, discarding any overflow.
func (b *CappedBuffer) Write(p []byte) (int, error) {
	if b.Max <= 0 {
		return len(p), nil
	}
	remain := b.Max - b.buf.Len()
	if remain > 0 {
		if len(p) > remain {
			b.buf.Write(p[:remain])
		} else {
			b.buf.Write(p)
		}
	}
	return len(p), nil
}

// Bytes returns the retained bytes.
func (b *CappedBuffer) Bytes() []byte {
	return b.buf.Bytes()
}

var httpURLQueryRE = regexp.MustCompile(`(https?://[^\s"'<>?#]+)\?[^\s"'<>#]+`)

// RedactURLQueries replaces query strings on HTTP/HTTPS URLs inside s so signed
// CDN URLs cannot leak via logs or error messages.
func RedactURLQueries(s string) string {
	return httpURLQueryRE.ReplaceAllString(s, "$1?[REDACTED]")
}

// FormatCommandError builds a wrapped error that preserves err (and optional
// sentinel) for errors.Is/errors.As while redacting and bounding stderr text.
func FormatCommandError(op, target string, sentinel, err error, stderr []byte) error {
	msg := RedactURLQueries(strings.TrimSpace(string(stderr)))
	if len(msg) > maxErrorStderrLen {
		msg = "..." + msg[len(msg)-maxErrorStderrLen:]
	}
	safeTarget := RedactURLQueries(target)

	switch {
	case sentinel != nil && msg != "":
		return fmt.Errorf("%w (%s %q): %w: %s", sentinel, op, safeTarget, err, msg)
	case sentinel != nil:
		return fmt.Errorf("%w (%s %q): %w", sentinel, op, safeTarget, err)
	case msg != "":
		return fmt.Errorf("%s %q: %w: %s", op, safeTarget, err, msg)
	default:
		return fmt.Errorf("%s %q: %w", op, safeTarget, err)
	}
}
