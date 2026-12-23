package source

import (
	"context"
	"io"
	"sync"

	"github.com/longbai/cloudphotos/internal/cloud"
	"github.com/longbai/cloudphotos/internal/gallery/apperr"
	"github.com/longbai/cloudphotos/internal/gallery/model"
)

// ReadBatch bounds concurrent range readers and preserves resource order.
func ReadBatch(ctx context.Context, rs []model.Resource, workers int, read func(context.Context, int, model.Resource) MetadataReading) []MetadataReading {
	out := make([]MetadataReading, len(rs))
	ParallelFor(len(rs), workers, func(i int) {
		if err := ctx.Err(); err != nil {
			out[i].Err = err
			return
		}
		out[i] = read(ctx, i, rs[i])
	})
	return out
}

// ParallelFor runs one job per index with bounded concurrency. Each job owns its output slot.
func ParallelFor(n, workers int, job func(int)) {
	workers = min(n, max(1, min(workers, 12)))
	var wg sync.WaitGroup
	jobs := make(chan int, workers)
	for range workers {
		wg.Go(func() {
			for i := range jobs {
				job(i)
			}
		})
	}
	for i := range n {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
}

// ReadStreamMetadata closes each bounded stream before requesting another range.
func ReadStreamMetadata(r model.Resource, open func(start, end int64) (io.ReadCloser, error)) MetadataReading {
	return ReadMetadata(r, func(start, n int64) ([]byte, error) {
		body, err := open(start, start+n)
		if err != nil {
			return nil, err
		}
		defer body.Close()
		data := make([]byte, n)
		_, err = io.ReadFull(body, data)
		return data, err
	})
}

func PreviewBatch(ctx context.Context, rs []model.Resource, read func(model.Resource) ([]byte, error)) ([]cloud.Preview, error) {
	out := make([]cloud.Preview, len(rs))
	for i, r := range rs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		out[i].Data, out[i].Err = read(r)
		if apperr.Code(out[i].Err) == apperr.Login {
			return nil, out[i].Err
		}
	}
	return out, nil
}
