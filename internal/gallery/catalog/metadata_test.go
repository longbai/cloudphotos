package catalog

import (
	"context"
	"strings"
	"testing"

	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	"github.com/longbai/cloudphotos/internal/gallery/model"
	"github.com/longbai/cloudphotos/internal/gallery/source"
	"github.com/longbai/cloudphotos/internal/gallery/transfer"
)

func TestOriginalCaptureTime(t *testing.T) {
	const original = "2020-01-02T03:04:05"
	p := mediaMetadata{exif: &model.EXIF{DateTimeOriginal: original, OffsetTimeOriginal: "+08:00"}}
	a := model.Asset{}
	applyMetadata(&a, p)
	if a.TakenLocal != original || a.TakenOffset != "+08:00" {
		t.Fatal("missing original capture time")
	}
	a.TakenLocal = "2021-01-02T03:04:05"
	a.TakenOffset = "+07:00"
	applyMetadata(&a, p)
	if a.TakenLocal != "2021-01-02T03:04:05" || a.TakenOffset != "+07:00" {
		t.Fatal("provider time overwritten")
	}
	a = model.Asset{}
	p.exif.DateTimeOriginal = "2020-13-32T03:04:05"
	applyMetadata(&a, p)
	if a.TakenLocal != "" || a.TakenOffset != "" {
		t.Fatal("invalid capture time accepted")
	}
}

type partialBatch struct{}

func (partialBatch) ReadMetadataBatch(_ context.Context, rs []model.Resource, _ int) []source.MetadataReading {
	out := make([]source.MetadataReading, len(rs))
	if len(rs) != 2 {
		return nil
	}
	out[0].Err = apperr.New(apperr.Login, "expired")
	out[1].EXIF = &model.EXIF{Model: "LensTest", DateTimeOriginal: "2020-02-03T12:34:56"}
	return out
}

func TestMetadataKeepsSuccessAfterFailure(t *testing.T) {
	c, err := Open(t.TempDir(), "default", true)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err = c.Bind(KindCloud, []string{"test"}); err != nil {
		t.Fatal(err)
	}
	scan, err := c.BeginScan(model.Capabilities{})
	if err != nil {
		t.Fatal(err)
	}
	var rows []model.Asset
	for _, id := range []string{"a", "b"} {
		r := model.Resource{Role: model.RoleOriginal, Name: id + ".jpg", SourceKey: "test", Version: "1", SHA256: strings.Repeat("a", 64), Size: 100, Quality: model.QualityOriginal}
		rows = append(rows, model.Asset{ID: id, Name: r.Name, Type: model.TypePhoto, SourceKey: "test", MetadataPending: true, Resources: []model.Resource{r}})
	}
	rows[1].Favorite, rows[1].Title, rows[1].Latitude, rows[1].Longitude = new(false), new(""), new(0.0), new(1.0)
	if err = c.WritePage(scan, rows, ""); err != nil {
		t.Fatal(err)
	}
	if _, err = c.Publish(scan); err != nil {
		t.Fatal(err)
	}
	if _, err = c.IndexMetadata(t.Context(), partialBatch{}, 2, nil, nil); apperr.Code(err) != apperr.Login {
		t.Fatal("lost login failure", err)
	}
	snap, err := c.LoadActive()
	if err != nil {
		t.Fatal(err)
	}
	a, b := snap.Assets[0], snap.Assets[1]
	if a.Favorite != nil || a.Title != nil || a.Latitude != nil || b.Favorite == nil || *b.Favorite || b.Title == nil || *b.Title != "" || b.Latitude == nil || *b.Latitude != 0 {
		t.Fatal("NULL and known zero values must remain distinct")
	}
	if !snap.Assets[0].MetadataPending || snap.Assets[1].MetadataPending || snap.Assets[1].TakenLocal != "2020-02-03T12:34:56" {
		t.Fatal("wrong metadata after partial success")
	}
}

func TestConcurrentReadCannotReplacePendingSnapshot(t *testing.T) {
	c, err := Open(t.TempDir(), "default", true)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	lock, err := transfer.AcquireLock(c.Dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	if _, err = c.IndexMetadata(t.Context(), partialBatch{}, 2, nil, nil); err == nil || !strings.Contains(err.Error(), "another scan") {
		t.Fatal(err)
	}
}

type assetListing struct {
	source.Source
	partialBatch
	items []model.Asset
}

func (s assetListing) ListAssets(context.Context, string) ([]model.Asset, string, error) {
	return s.items, "", nil
}
func (assetListing) ListAlbums(context.Context) ([]model.Album, error) { return nil, nil }
func (assetListing) Warnings() []string                                { return nil }
func (assetListing) Capabilities(context.Context) (model.Capabilities, error) {
	return model.Capabilities{Location: true}, nil
}

func TestMetadataFollowsIDAcrossAlbums(t *testing.T) {
	c, err := Open(t.TempDir(), "default", true)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.Bind(KindCloud, []string{"fixture"}); err != nil {
		t.Fatal(err)
	}
	item := func(id, album, digest string) model.Asset {
		res := model.Resource{Role: model.RoleOriginal, Name: id + ".mov", SourceKey: "fixture", Locator: album + "|" + id, SHA256: digest, Version: album}
		return model.Asset{ID: id, Name: res.Name, AlbumIDs: []string{album}, Type: model.TypeVideo, SourceKey: "fixture", Resources: []model.Resource{res}}
	}
	scan := func(items ...model.Asset) {
		t.Helper()
		if _, err := c.Scan(t.Context(), assetListing{items: items}, false, nil); err != nil {
			t.Fatal(err)
		}
	}
	digest := strings.Repeat("a", 64)
	a := item("a", "one", digest)
	a.Latitude, a.Longitude = new(1.0), new(2.0)
	scan(a)
	// Existing catalogs stored the digest instead of the ID in the completion marker.
	if _, err := c.DB.Exec("UPDATE assets SET metadata_key=?", "sha256:"+digest); err != nil {
		t.Fatal(err)
	}
	scan(item("a", "two", strings.Repeat("b", 64)), item("b", "one", digest))
	snap, err := c.LoadActive()
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Assets) != 2 {
		t.Fatal("expected two independent assets")
	}
	moved, other := snap.Assets[0], snap.Assets[1]
	if moved.MetadataPending || moved.Latitude == nil || *moved.Latitude != 1 || moved.Primary().Locator != "two|a" {
		t.Fatal("the same ID must keep its metadata and use its new locator")
	}
	if !other.MetadataPending || other.Latitude != nil || other.Longitude != nil {
		t.Fatal("another ID inherited the old location")
	}
}
