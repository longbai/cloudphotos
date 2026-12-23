package cloud

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// Request describes a single read. Label must be safe to display in errors.
// Use Form for replayable POSTs or Method and Body for other payloads.
type Request struct {
	Client             *http.Client
	Label, URL, Method string
	Query, Form        url.Values
	Body               io.Reader
	Header             http.Header
	Cookies            []*http.Cookie
	Trusted            func(*url.URL) bool
	// Check handles service-specific errors before standard HTTP status checks.
	Check        func(*http.Response) error
	Range        string
	AllowPartial bool
}

// Send returns all HTTP statuses for protocols with custom success criteria.
// The caller must close the body. Transport errors never expose the URL.
func (r Request) Send(ctx context.Context) (*http.Response, error) {
	if r.Form != nil {
		r.Method, r.Body = http.MethodPost, strings.NewReader(r.Form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, r.Method, r.URL, r.Body)
	if err != nil || (r.Trusted != nil && !r.Trusted(req.URL)) {
		return nil, fmt.Errorf("invalid %s URL", r.Label)
	}
	if q := r.Query.Encode(); q != "" {
		// Preserve the exact encoding and order of existing signed parameters.
		if req.URL.RawQuery != "" {
			req.URL.RawQuery += "&"
		}
		req.URL.RawQuery += q
	}
	for key, values := range r.Header {
		for _, value := range values {
			req.Header.Add(key, value)
		}
	}
	if r.Form != nil && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if r.Range != "" {
		req.Header.Set("Range", r.Range)
	}
	for _, ck := range r.Cookies {
		if ck != nil && (ck.Path == "" || ck.Path == "/" || req.URL.Path == ck.Path || strings.HasPrefix(req.URL.Path, ck.Path+"/")) {
			req.AddCookie(ck)
		}
	}
	resp, err := r.Client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &TempError{Msg: r.Label + " request failed"}
	}
	// Custom transports may omit the originating request.
	if resp.Request == nil {
		resp.Request = req
	}
	return resp, nil
}

// Do checks service errors and HTTP status, closing rejected responses.
func (r Request) Do(ctx context.Context) (*http.Response, error) {
	resp, err := r.Send(ctx)
	if err != nil {
		return nil, err
	}
	if r.Check != nil {
		err = r.Check(resp)
	}
	partial := resp.StatusCode == http.StatusPartialContent && (r.AllowPartial || r.Range != "")
	if err == nil && (resp.StatusCode == http.StatusOK || partial) {
		return resp, nil
	}
	resp.Body.Close()
	if err != nil {
		return nil, err
	}
	return nil, StatusError(resp, fmt.Sprintf("%s HTTP %d", r.Label, resp.StatusCode))
}

// StatusError classifies a rejected response using a safe, caller-supplied message.
func StatusError(resp *http.Response, msg string) error {
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return &TempError{Msg: msg, RetryDelay: ParseRetryAfter(resp.Header.Get("Retry-After"))}
	}
	return errors.New(msg)
}

// Open validates a half-open original byte range. Unknown sizes allow only
// a full read (start zero, end equal to the negative size).
func (r Request) Open(ctx context.Context, size, start, end int64) (io.ReadCloser, error) {
	if size < 0 && (start != 0 || end != size) || size >= 0 && (start < 0 || end < start || end > size) {
		return nil, fmt.Errorf("invalid %s byte range", r.Label)
	}
	if start == end {
		return http.NoBody, nil
	}
	partial := start != 0 || end != size
	if partial {
		r.Range = fmt.Sprintf("bytes=%d-%d", start, end-1)
	}
	r.AllowPartial = size >= 0
	resp, err := r.Do(ctx)
	if err != nil {
		return nil, err
	}
	valid := !partial
	if resp.StatusCode == http.StatusPartialContent {
		valid = resp.Header.Get("Content-Range") == fmt.Sprintf("bytes %d-%d/%d", start, end-1, size)
	}
	typ := strings.ToLower(resp.Header.Get("Content-Type"))
	if !valid || strings.Contains(typ, "json") || strings.HasPrefix(typ, "text/") || (size >= 0 && resp.ContentLength >= 0 && resp.ContentLength != end-start) {
		resp.Body.Close()
		return nil, fmt.Errorf("%s original size or byte range mismatch", r.Label)
	}
	return RetryStream{ReadCloser: resp.Body, Msg: "interrupted " + r.Label + " download"}, nil
}

// JPEG downloads and validates a bounded preview.
func (r Request) JPEG(ctx context.Context, maxBytes int64) ([]byte, error) {
	resp, err := r.Do(ctx)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return ReadJPEG(resp.Body, maxBytes, 32e6)
}
