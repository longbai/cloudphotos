package cloud

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"
)

type errReader struct{ err error }

func (e errReader) Read([]byte) (int, error) { return 0, e.err }
func (e errReader) Close() error             { return nil }

func TestRetryStream(t *testing.T) {
	s := RetryStream{ReadCloser: errReader{err: io.ErrUnexpectedEOF}, Msg: "interrupted"}
	_, err := s.Read(make([]byte, 8))
	var tmp interface{ Temporary() bool }
	if !errors.As(err, &tmp) || !tmp.Temporary() || err.Error() != "interrupted" {
		t.Fatalf("expected temporary error, got %v", err)
	}
	for _, ctxErr := range []error{context.Canceled, context.DeadlineExceeded} {
		s = RetryStream{ReadCloser: errReader{err: ctxErr}, Msg: "interrupted"}
		_, err = s.Read(make([]byte, 8))
		if !errors.Is(err, ctxErr) {
			t.Fatalf("expected %v preserved, got %v", ctxErr, err)
		}
	}
}

func TestParseRetryAfter(t *testing.T) {
	if got := ParseRetryAfter("5"); got != 5*time.Second {
		t.Fatalf("got %v", got)
	}
	if got := ParseRetryAfter("9999"); got != maxRetryAfter {
		t.Fatalf("expected cap %v, got %v", maxRetryAfter, got)
	}
	if got := ParseRetryAfter("invalid"); got != 0 {
		t.Fatalf("expected 0, got %v", got)
	}
}
