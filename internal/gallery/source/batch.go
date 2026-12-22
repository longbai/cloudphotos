package source

import (
	"context"
	"sync"

	"github.com/longbai/cloudphotos/internal/gallery/model"
)

// ReadBatch bounds concurrent range readers and preserves resource order.
func ReadBatch(ctx context.Context, rs []model.Resource, workers int, read func(context.Context, int, model.Resource) MetadataReading) []MetadataReading {
	out := make([]MetadataReading, len(rs))
	jobs := make(chan int, len(rs))
	for i := range rs {
		jobs <- i
	}
	close(jobs)
	var wg sync.WaitGroup
	for range min(len(rs), max(1, min(workers, 12))) {
		wg.Go(func() {
			for i := range jobs {
				if err := ctx.Err(); err != nil {
					out[i].Err = err
					continue
				}
				out[i] = read(ctx, i, rs[i])
			}
		})
	}
	wg.Wait()
	return out
}
