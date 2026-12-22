package mac

import (
	"context"
	"errors"
	"io"
	"os"

	"github.com/longbai/cloudphotos/internal/cloud"
	"github.com/longbai/cloudphotos/internal/gallery/model"
)

var _ cloud.Client = (*Bridge)(nil)

// The native Photos database supplies the UUID in Locator. PhotoKit
// resolves it against the system library verified by the bridge.
func (b *Bridge) Previews(ctx context.Context, rs []model.Resource, large bool) ([]cloud.Preview, error) {
	out := make([]cloud.Preview, len(rs))
	for i, r := range rs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		out[i].Data, out[i].Err = b.Preview(r.Locator, large)
	}
	return out, nil
}

// OpenStream exposes a PhotoKit download to stream consumers. The native
// exporter can use Download directly when it needs the original filename.
func (b *Bridge) OpenStream(ctx context.Context, r model.Resource, offset int64) (io.ReadCloser, error) {
	if offset != 0 {
		return nil, errors.New("PhotoKit does not support range requests")
	}
	if b.Database == "" || r.Locator == "" {
		return nil, errors.New("missing Photos library or UUID")
	}
	role := r.Role
	if role == model.RoleLiveVideo {
		role = "live"
	}
	switch role {
	case "original", "edited", "live", "edited-live", "raw", "aae":
	default:
		return nil, errors.New("unsupported PhotoKit resource")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "cloudphotos-stream-")
	if err != nil {
		return nil, err
	}
	path, err := b.Download(r.Locator, role, dir)
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	return &photoStream{File: f, dir: dir}, nil
}

type photoStream struct {
	*os.File
	dir string
}

func (s *photoStream) Close() error { return errors.Join(s.File.Close(), os.RemoveAll(s.dir)) }
