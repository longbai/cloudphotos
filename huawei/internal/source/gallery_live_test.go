//go:build live

package source

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"testing"

	"github.com/longbai/cloudphotos/huawei/internal/auth"
	"github.com/longbai/cloudphotos/internal/storage"
)

func TestLiveGallery(t *testing.T) {
	if os.Getenv("CLOUDPHOTOS_TEST_HUAWEI") != "1" {
		t.Skip("set CLOUDPHOTOS_TEST_HUAWEI=1 for live Huawei tests")
	}
	cfg, err := storage.Huawei.Dir()
	if err != nil {
		t.Fatal(err)
	}
	session, err := auth.Load(cfg, "default")
	if err != nil {
		t.Fatal(err)
	}
	c := NewCloud(*session, nil)
	albums, err := c.ListAlbums(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Log("albums", len(albums))
	assets, cursor, err := c.ListAssets(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Log("page one", len(assets))
	if cursor != "" {
		more, _, err := c.ListAssets(t.Context(), cursor)
		if err != nil {
			t.Fatal(err)
		}
		t.Log("page two", len(more))
	}
	for _, a := range assets {
		r := a.Primary()
		if r == nil || r.Size < 2 || r.Size > 2<<20 || r.SHA256 == "" {
			continue
		}
		hash := sha256.New()
		for _, off := range []int64{0, r.Size / 2} {
			stream, err := c.OpenStream(t.Context(), *r, off)
			if err != nil {
				t.Fatal(err)
			}
			length := r.Size / 2
			if off > 0 {
				length = r.Size - off
			}
			n, err := io.CopyN(hash, stream, length)
			stream.Close()
			if err != nil || n != length {
				t.Fatal("short download")
			}
		}
		if fmt.Sprintf("%x", hash.Sum(nil)) != r.SHA256 {
			t.Fatal("SHA-256 mismatch")
		}
		t.Log("resumed download verified")
		return
	}
	t.Skip("no small resource on page one")
}
