package memorytest

import (
	"context"

	"github.com/yeomyeonggeori/bluememo/bluememotest"
)

// LateQueryEmbedder embeds what is remembered and never what is asked: a query
// waits until its time is up, the way an embedding server on a busy machine
// answers after everybody has stopped waiting.
type LateQueryEmbedder struct {
	bluememotest.HashEmbedder
}

func (*LateQueryEmbedder) EmbedQuery(ctx context.Context, _ string) ([]float32, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}
