package memory_test

import (
	"context"
	"testing"

	"github.com/yeomyeonggeori/blueclaw/internal/memory"
	"github.com/yeomyeonggeori/blueclaw/internal/memory/memorytest"
	"github.com/yeomyeonggeori/bluememo"
	"github.com/yeomyeonggeori/bluememo/bluememotest"
)

func TestMaintenanceReachesEveryMemoryFile(t *testing.T) {
	stores, root := memorytest.OpenWithRoot(t)
	for _, scope := range []memory.Scope{memory.PersonScope("person-1"), memory.CircleScope("leadership"), memory.WorkspaceScope()} {
		memorytest.Remember(t, stores, scope, "이샘플 keeps the "+scope.Kind+" ledger")
	}
	if errorValue := stores.Close(); errorValue != nil {
		t.Fatalf("close: %v", errorValue)
	}
	embedder := &countingEmbedder{}
	reopened := memory.NewStores(root, bluememo.Configuration{Embedder: embedder, EmbeddingModel: "another-embed"}, memorytest.ReadsInThisProcess())
	t.Cleanup(func() { _ = reopened.Close() })

	if _, errorValue := reopened.Maintain(context.Background()); errorValue != nil {
		t.Fatalf("maintain: %v", errorValue)
	}

	if embedder.documentCount != 3 {
		t.Fatalf("a change of embedding model re-embedded %d of the 3 memories on disk", embedder.documentCount)
	}
}

func TestMaintenanceClosesTheFilesItOpenedForItself(t *testing.T) {
	stores, root := memorytest.OpenWithRoot(t)
	for _, scope := range []memory.Scope{memory.PersonScope("person-1"), memory.CircleScope("leadership"), memory.WorkspaceScope()} {
		memorytest.Remember(t, stores, scope, "이샘플 keeps the "+scope.Kind+" ledger")
	}
	if errorValue := stores.Close(); errorValue != nil {
		t.Fatalf("close: %v", errorValue)
	}
	reopened := memory.NewStores(root, bluememo.Configuration{Embedder: bluememotest.HashEmbedder{}, EmbeddingModel: "test-embed"}, memorytest.ReadsInThisProcess())
	t.Cleanup(func() { _ = reopened.Close() })

	if _, errorValue := reopened.Maintain(context.Background()); errorValue != nil {
		t.Fatalf("maintain: %v", errorValue)
	}

	if held := memory.OpenFileCount(reopened); held != 0 {
		t.Fatalf("maintenance left %d memory files open that no write had opened", held)
	}
}

func TestMaintenanceLeavesAFileAWriteOpenedUsable(t *testing.T) {
	stores := memorytest.Open(t)
	scope := memory.PersonScope("person-1")
	memorytest.Remember(t, stores, scope, "이샘플 prefers the morning slot.")

	if _, errorValue := stores.Maintain(context.Background()); errorValue != nil {
		t.Fatalf("maintain: %v", errorValue)
	}

	memorytest.Remember(t, stores, scope, "이샘플 chairs the safety review.")
	if held := memorytest.Count(t, stores, scope); held != 2 {
		t.Fatalf("after maintenance the person holds %d memories, want both writes", held)
	}
}

type countingEmbedder struct {
	bluememotest.HashEmbedder
	documentCount int
}

func (embedder *countingEmbedder) EmbedDocuments(ctx context.Context, texts []string) ([][]float32, error) {
	embedder.documentCount += len(texts)
	return embedder.HashEmbedder.EmbedDocuments(ctx, texts)
}
