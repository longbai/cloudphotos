package cloud

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const maxRetryAfter = 2 * time.Minute

// TempError marks a redacted transient failure suitable for transfer retries.
type TempError struct {
	Msg        string
	RetryDelay time.Duration
}

func (e *TempError) Error() string             { return e.Msg }
func (e *TempError) Temporary() bool           { return true }
func (e *TempError) RetryAfter() time.Duration { return e.RetryDelay }

// ParseRetryAfter parses an HTTP Retry-After header bounded to a safe ceiling.
func ParseRetryAfter(header string) time.Duration {
	if header == "" {
		return 0
	}
	if secs, err := strconv.Atoi(strings.TrimSpace(header)); err == nil && secs > 0 {
		return min(time.Duration(secs)*time.Second, maxRetryAfter)
	}
	if t, err := http.ParseTime(header); err == nil {
		if d := time.Until(t); d > 0 {
			return min(d, maxRetryAfter)
		}
	}
	return 0
}

// RetryStream wraps a response body so mid-stream transport interruptions
// report as temporary while preserving context cancellation and deadlines.
type RetryStream struct {
	io.ReadCloser
	Msg string
}

func (s RetryStream) Read(p []byte) (int, error) {
	n, err := s.ReadCloser.Read(p)
	if err != nil && err != io.EOF {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return n, err
		}
		return n, &TempError{Msg: s.Msg}
	}
	return n, err
}

// CloneTransport clones http.DefaultTransport with a response-header timeout
// when rt is nil or the default transport.
func CloneTransport(rt http.RoundTripper, headerTimeout time.Duration) (http.RoundTripper, func()) {
	if rt == nil {
		rt = http.DefaultTransport
	}
	if tr, ok := rt.(*http.Transport); ok && tr == http.DefaultTransport {
		cloned := tr.Clone()
		cloned.ResponseHeaderTimeout = headerTimeout
		return cloned, cloned.CloseIdleConnections
	}
	return rt, func() {}
}
