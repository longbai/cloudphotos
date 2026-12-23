package cloud

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type trackedBody struct {
	io.Reader
	closed bool
}

func (b *trackedBody) Close() error { b.closed = true; return nil }

func TestRequestRange(t *testing.T) {
	body := &trackedBody{Reader: strings.NewReader("ab")}
	req := Request{
		URL: "https://example.invalid/files/a?z=%2f", Query: url.Values{"a": {"a b"}},
		Header: http.Header{"X-Test": {"value"}}, Form: url.Values{"meta": {"a+b"}},
		Cookies: []*http.Cookie{{Name: "a", Value: "1", Path: "/files"}, {Name: "b", Value: "2", Path: "/file"}},
		Client: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			if r.URL.RawQuery != "z=%2f&a=a+b" || r.Header.Get("Cookie") != "a=1" || r.Header.Get("Range") != "bytes=1-2" || r.Header.Get("X-Test") != "value" || r.Method != "POST" || r.PostFormValue("meta") != "a+b" {
				t.Fatal("incorrect request")
			}
			return &http.Response{StatusCode: 206, Header: http.Header{"Content-Range": {"bytes 1-2/4"}}, Body: body, ContentLength: 2}, nil
		})},
	}
	rc, err := req.Open(t.Context(), 4, 1, 3)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(rc)
	rc.Close()
	if err != nil || string(data) != "ab" || !body.closed || req.Header.Get("Range") != "" {
		t.Fatal("unexpected stream or mutated caller headers")
	}
}

func TestRequestFailures(t *testing.T) {
	for _, tc := range []struct {
		status            int
		contentRange, typ string
		length            int64
	}{
		{200, "", "", 2}, {206, "bytes 0-1/4", "", 2}, {206, "bytes 1-2/4", "", 3},
		{206, "bytes 1-2/4", "application/json", 2}, {429, "", "", 0}, {503, "", "", 0}, {403, "", "", 0},
	} {
		body := &trackedBody{Reader: strings.NewReader("")}
		req := Request{URL: "https://example.invalid/?secret", Label: "test", Client: &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: tc.status, Body: body, ContentLength: tc.length, Header: http.Header{
				"Content-Range": {tc.contentRange}, "Content-Type": {tc.typ}, "Retry-After": {"9"},
			}}, nil
		})}}
		_, err := req.Open(t.Context(), 4, 1, 3)
		if err == nil || !body.closed || strings.Contains(err.Error(), "secret") {
			t.Fatalf("unexpected failure handling for %+v", tc)
		}
		var temp *TempError
		if errors.As(err, &temp) != (tc.status == 429 || tc.status == 503) || temp != nil && temp.RetryDelay != 9*time.Second {
			t.Fatal(err)
		}
	}
}

func TestRequestTrustAndCancellation(t *testing.T) {
	req := Request{URL: "https://example.invalid/?secret", Label: "test", Trusted: func(*url.URL) bool { return false }}
	if _, err := req.Do(t.Context()); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatal("unsafe URL handling")
	}
	req.Trusted = nil
	req.Client = &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) { return nil, errors.New("secret") })}
	if _, err := req.Do(t.Context()); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatal("transport error leaked")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := req.Do(ctx); err != context.Canceled {
		t.Fatal(err)
	}
}
