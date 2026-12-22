//go:build live

package baidu

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/longbai/cloudphotos/internal/gallery/model"
	"github.com/longbai/cloudphotos/internal/storage"
)

// TestLiveCameraSample never publishes a partial catalog or prints private paths.
func TestLiveCameraSample(t *testing.T) {
	if os.Getenv("CLOUDPHOTOS_TEST_BAIDU") != "1" {
		t.Skip("requires an authorized Baidu session")
	}
	dir, err := storage.Baidu.Dir()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "session.json"))
	if err != nil {
		t.Fatal(err)
	}
	var s session
	if err = json.Unmarshal(raw, &s); err != nil {
		t.Fatal("invalid session file")
	}
	c := newClient(s, http.DefaultTransport)
	ctx := t.Context()
	c.key, err = c.identity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	albums, err := c.ListAlbums(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("camera albums: %d", len(albums))
	cursor := ""
	for {
		assets, next, err := c.ListAssets(ctx, cursor)
		if err != nil {
			t.Fatal(err)
		}
		for _, asset := range assets {
			if asset.Type != model.TypePhoto {
				continue
			}
			r := *asset.Primary()
			x := c.readMetadata(ctx, r)
			if x.Err != nil {
				t.Errorf("metadata: %v", x.Err)
			} else {
				t.Logf("metadata read, EXIF present: %t", x.EXIF != nil)
			}
			if _, err = c.preview(ctx, r, "360"); err != nil {
				t.Errorf("preview: %v", err)
			}
			return
		}
		if next == "" {
			t.Fatal("no photo in Camera")
		}
		cursor = next
	}
}

// TestPublicQR uses a fresh HTTP cookie jar and discards the terminal output.
func TestPublicQR(t *testing.T) {
	if os.Getenv("CLOUDPHOTOS_TEST_BAIDU_QR") != "1" {
		t.Skip("requires the public Netdisk login service")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	p := newPassportLogin(http.DefaultTransport)
	sign, err := p.show(ctx, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if sign == "" {
		t.Fatal("missing channel")
	}
	t.Log("rendered QR")
	ticket, scanned, err := p.poll(ctx, sign)
	if err != nil {
		t.Fatal(err)
	}
	if ticket != "" || scanned {
		t.Fatal("unexpected confirmation")
	}
}
