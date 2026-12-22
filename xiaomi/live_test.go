//go:build live

package xiaomi

import (
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"testing"

	"github.com/longbai/cloudphotos/internal/gallery/model"
	"github.com/longbai/cloudphotos/internal/qr"
	"github.com/longbai/cloudphotos/internal/storage"
	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"
)

func TestPublicQR(t *testing.T) {
	if os.Getenv("CLOUDPHOTOS_TEST_XIAOMI_QR") != "1" {
		t.Skip("requires the public Xiaomi login service")
	}
	ch, err := newClient(http.DefaultTransport).issue(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), "GET", ch.QR, nil)
	if err != nil || !trusted(req.URL) {
		t.Fatal("invalid image URL")
	}
	res, err := newClient(http.DefaultTransport).http.Do(req)
	if err != nil {
		t.Fatal("image request failed")
	}
	defer res.Body.Close()
	img, _, err := image.Decode(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		t.Fatal(err)
	}
	bmp, err := gozxing.NewBinaryBitmapFromImage(img)
	if err != nil {
		t.Fatal(err)
	}
	code, err := qrcode.NewQRCodeReader().DecodeWithoutHints(bmp)
	if err != nil || code.GetText() != ch.LoginURL {
		t.Fatal("official QR mismatch")
	}
	if err = qr.RenderQR(io.Discard, ch.LoginURL); err != nil {
		t.Fatal(err)
	}
}

// TestGallerySample reads one signed-in photo, never stores original bytes,
// and checks both preview sizes and a resumed read.
func TestGallerySample(t *testing.T) {
	if os.Getenv("CLOUDPHOTOS_TEST_XIAOMI") != "1" {
		t.Skip("requires an authorized Xiaomi session")
	}
	dir, err := storage.Xiaomi.Dir()
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	conn, err := connect(ctx, dir, io.Discard, http.DefaultTransport, false)
	if err != nil {
		t.Fatal(err)
	}
	g := conn.Client
	defer g.Close()
	if _, err := g.ListAlbums(ctx); err != nil {
		t.Fatal(err)
	}
	cursor := ""
	for {
		rows, next, err := g.ListAssets(ctx, cursor)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range rows {
			if a.Type != model.TypePhoto || a.Primary() == nil || a.Primary().Size < 64 {
				continue
			}
			r := *a.Primary()
			rs := []model.Resource{r}
			if x := g.ReadMetadataBatch(ctx, rs, 1); len(x) != 1 || x[0].Err != nil {
				t.Fatal("metadata read failed")
			}
			for _, large := range []bool{false, true} {
				results, err := g.Previews(ctx, rs, large)
				if err != nil || len(results) != 1 || results[0].Err != nil || len(results[0].Data) == 0 {
					t.Fatal("preview failed")
				}
			}
			b, err := g.OpenStream(ctx, r, r.Size-64)
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			n, err := io.Copy(io.Discard, io.LimitReader(b, 65))
			if err != nil || n != 64 {
				t.Fatal("resumed read failed")
			}
			return
		}
		if next == "" {
			t.Skip("no sample photo")
		}
		cursor = next
	}
}
