package source

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/longbai/cloudphotos/huawei/internal/apperr"
	"github.com/longbai/cloudphotos/huawei/internal/model"
)

const gpsWindow = 128 << 10

func ValidGPS(lat, lon *float64) bool {
	return lat != nil && lon != nil && *lat >= -90 && *lat <= 90 && *lon >= -180 && *lon <= 180 && (*lat != 0 || *lon != 0)
}

// Common QuickTime ©xyz and com.apple.quicktime.location.ISO6709 values.
var isoPosition = regexp.MustCompile(`([+-][0-9]{2}\.[0-9]+)([+-][0-9]{3}\.[0-9]+)(?:[+-][0-9]+(?:\.[0-9]+)?)?/`)

func videoGPS(data []byte) (*float64, *float64) {
	for _, m := range isoPosition.FindAllSubmatch(data, -1) {
		lat, e1 := strconv.ParseFloat(string(m[1]), 64)
		lon, e2 := strconv.ParseFloat(string(m[2]), 64)
		if e1 == nil && e2 == nil && ValidGPS(&lat, &lon) {
			return &lat, &lon
		}
	}
	return videoLoci(data)
}

func imageGPS(data []byte) (*float64, *float64) {
	return imageInfo(data, nil)
}
func imageInfo(data []byte, info *model.EXIF) (*float64, *float64) {
	// EXIF items in HEIF may contain a TIFF header without the JPEG APP1 prefix.
	for _, magic := range [][]byte{[]byte("II*\x00"), []byte("MM\x00*")} {
		rest := data
		for i := 0; i < 16; i++ {
			pos := bytes.Index(rest, magic)
			if pos < 0 {
				break
			}
			var tags model.EXIF
			_, _, lat, lon := parseTIFFInfo(rest[pos:], &tags)
			if info != nil && *info == (model.EXIF{}) {
				*info = tags
			}
			if ValidGPS(lat, lon) {
				return lat, lon
			}
			rest = rest[pos+4:]
		}
	}
	return nil, nil
}

func (c *CloudClient) gpsBytes(ctx context.Context, r model.Resource, start, n int64, raw string) ([]byte, error) {
	b := make([]byte, n)
	for attempt := 0; ; attempt++ {
		var stream io.ReadCloser
		var err error
		if raw != "" {
			stream, err = c.downloadRange(ctx, raw, start, n)
		} else {
			stream, err = c.openRange(ctx, r, start, n)
		}
		if err == nil {
			_, err = io.ReadFull(stream, b)
			stream.Close()
			if err == nil {
				return b, nil
			}
		}
		var tmp *cloudTempErr
		if attempt >= 2 || !errors.As(err, &tmp) {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(max(time.Second<<attempt, tmp.retryAfter)):
		}
	}
}

// GPS reads bounded ranges only. An error leaves this resource eligible for retry.
func (c *CloudClient) GPS(ctx context.Context, r model.Resource) (*float64, *float64, error) {
	x := c.readGPS(ctx, r, "")
	return x.Lat, x.Lon, x.Err
}
func (c *CloudClient) readGPS(ctx context.Context, r model.Resource, raw string) (x GPSReading) {
	var tags model.EXIF
	x.Lat, x.Lon, x.Err = readMetadata(r, func(start, n int64) ([]byte, error) { return c.gpsBytes(ctx, r, start, n, raw) }, &tags)
	if tags != (model.EXIF{}) {
		x.EXIF = &tags
	}
	return x
}
func readMetadata(r model.Resource, fetch rangeReader, info *model.EXIF) (*float64, *float64, error) {
	ext := strings.ToLower(path.Ext(r.Name))
	video := videoExts[strings.TrimPrefix(ext, ".")]
	if r.Size <= 0 || (!video && !photoExts[strings.TrimPrefix(ext, ".")]) {
		return nil, nil, nil
	}
	n := min(int64(gpsWindow), r.Size)
	heif := ext == ".heic" || ext == ".heif"
	if heif {
		n = min(n, 16<<10)
	}
	head, err := fetch(0, n)
	if err != nil {
		return nil, nil, err
	}
	read := func(b []byte) (*float64, *float64) { return imageInfo(b, info) }
	if video {
		read = videoGPS
	}
	if heif {
		if len(findBox(head, "meta")) == 0 && r.Size > n {
			more, err := fetch(n, min(r.Size, gpsWindow)-n)
			if err != nil {
				return nil, nil, err
			}
			head = append(head, more...)
			n = int64(len(head))
		}
		_, _, lat, lon, err := readHEIFInfo(head, r.Size, fetch, info)
		if err != nil || lat != nil {
			return lat, lon, err
		}
		if n < min(r.Size, gpsWindow) {
			more, err := fetch(n, min(r.Size, gpsWindow)-n)
			if err != nil {
				return nil, nil, err
			}
			head = append(head, more...)
			n = int64(len(head))
		}
	}
	lat, lon := read(head)
	if lat == nil && n < r.Size && (video || heif) {
		start := max(n, r.Size-gpsWindow)
		tail, err := fetch(start, r.Size-start)
		if err != nil {
			return nil, nil, err
		}
		if start == n {
			tail = append(head, tail...)
		}
		lat, lon = read(tail)
	}
	if video && lat == nil && len(head) >= 8 && string(head[4:8]) == "ftyp" {
		return movieMetadataGPS(head, r.Size, fetch)
	}
	return lat, lon, nil
}

type MetadataSource interface {
	GPSBatch(context.Context, []model.Resource, int) []GPSReading
}
type GPSReading struct {
	EXIF     *model.EXIF
	Lat, Lon *float64
	Err      error
}

func (c *CloudClient) gpsLinks(ctx context.Context, rs []model.Resource) ([]string, error) {
	refs := make([]galleryRef, len(rs))
	for i, r := range rs {
		album, id, ok := strings.Cut(r.Locator, "|")
		if !ok || album == "" || id == "" || r.SourceKey != c.key {
			return nil, fmt.Errorf("invalid GPS resource")
		}
		refs[i] = galleryRef{AlbumID: album, UniqueID: id}
	}
	files, err := c.details(ctx, refs)
	if err != nil {
		return nil, err
	}
	for i, ref := range refs {
		f := files[ref.UniqueID]
		r := rs[i]
		if *f.Size != r.Size || r.SHA256 != "" && !strings.EqualFold(f.SHA256, r.SHA256) {
			return nil, fmt.Errorf("gallery changed during GPS scan")
		}
		refs[i].FileName = f.FileName
		refs[i].OwnerAndUniqueID = f.OwnerAndUniqueID
	}
	links, err := c.originalURLs(ctx, refs)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(rs))
	for i, ref := range refs {
		out[i], err = links[ref.UniqueID].validated(rs[i].SHA256)
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// GPSBatch keeps session preparation serialized, then shares the prepared
// cookie jar across independent bounded GETs. Results preserve input order.
func (c *CloudClient) GPSBatch(ctx context.Context, rs []model.Resource, workers int) []GPSReading {
	out := make([]GPSReading, len(rs))
	if len(rs) == 0 {
		return out
	}
	if len(rs) == 1 || workers == 1 {
		for i, r := range rs {
			if ctx.Err() != nil {
				out[i].Err = ctx.Err()
				continue
			}
			out[i] = c.readGPS(ctx, r, "")
			if apperr.Code(out[i].Err) == apperr.Login {
				break
			}
		}
		return out
	}
	c.galleryMu.Lock()
	urls, err := c.gpsLinks(ctx, rs)
	if err != nil {
		c.galleryMu.Unlock()
		// Isolate stale IDs or a server which only accepts smaller batches.
		var temp *cloudTempErr
		if ctx.Err() == nil && apperr.Code(err) != apperr.Login && !errors.As(err, &temp) {
			mid := len(rs) / 2
			left := c.GPSBatch(ctx, rs[:mid], workers)
			right := c.GPSBatch(ctx, rs[mid:], workers)
			return append(left, right...)
		}
		for i := range out {
			out[i].Err = err
		}
		return out
	}
	var wg sync.WaitGroup
	workers = max(1, min(workers, len(rs), 12))
	jobs := make(chan int, len(rs))
	for i := range rs {
		jobs <- i
	}
	close(jobs)
	for range workers {
		wg.Go(func() {
			for i := range jobs {
				if ctx.Err() != nil {
					out[i].Err = ctx.Err()
					continue
				}
				x := &out[i]
				*x = c.readGPS(ctx, rs[i], urls[i])
			}
		})
	}
	wg.Wait()
	c.galleryMu.Unlock()
	for i := range out {
		if errors.Is(out[i].Err, errLinkRejected) && ctx.Err() == nil {
			out[i] = c.readGPS(ctx, rs[i], "")
		}
	}
	return out
}
