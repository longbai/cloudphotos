package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/longbai/cloudphotos/apple2/mac"
)

func TestWatch(t *testing.T) {
	count, seen := 0, 0
	err := watchSelection("db", time.Millisecond, func(mac.Request) ([]string, error) {
		count++
		if count < 3 {
			return []string{"A"}, nil
		}
		return nil, nil
	}, func(ids []string) error {
		seen++
		if len(ids) == 0 {
			return io.EOF
		}
		return nil
	})
	if !errors.Is(err, io.EOF) || seen != 2 {
		t.Fatal(seen, err)
	}
}

func TestBrowse(t *testing.T) {
	var shown []string
	err := browseSelection(strings.NewReader("n\np\nq\n"), io.Discard, "", func(mac.Request) ([]string, error) { return []string{"A", "B"}, nil }, func(ids []string) error { shown = append(shown, ids...); return nil })
	if err != nil || strings.Join(shown, "") != "ABA" {
		t.Fatal(err, shown)
	}
}

func TestIndependentPreflight(t *testing.T) {
	var b bytes.Buffer
	err := reportPreflight(&b, "db", true, func(string) error { return os.ErrPermission }, func(string) error { return nil }, func() error { return io.ErrClosedPipe })
	if !errors.Is(err, os.ErrPermission) || !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal(err)
	}
	var fields map[string]any
	if json.Unmarshal(b.Bytes(), &fields) != nil || fields["active"] != true || fields["database_readable"] != false || fields["photokit_ready"] != false {
		t.Fatal(b.String())
	}
}
