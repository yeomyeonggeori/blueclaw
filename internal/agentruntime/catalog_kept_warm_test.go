//go:build !nobundledharness

package agentruntime

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yeomyeonggeori/blueclaw/internal/capability"
)

type catalogCountingDiscoveries struct {
	recordCatalogStandIn
	discoveries atomic.Int32
}

func (catalog *catalogCountingDiscoveries) DiscoverTools(context.Context, string) ([]capability.ToolDescriptor, error) {
	catalog.discoveries.Add(1)
	return []capability.ToolDescriptor{aDescriptor("task_add", capability.AnsweredByRecord)}, nil
}

func aBuilderRefreshingEvery(refreshAfter time.Duration, keptWarmFor time.Duration) *ToolCatalogBuilder {
	builder := NewToolCatalogBuilder()
	builder.caches.catalogRefreshAfter = refreshAfter
	builder.caches.catalogKeptWarmFor = keptWarmFor
	return builder
}

func TestACatalogSomebodyAskedForIsRefreshedBeforeATurnWouldWaitForIt(t *testing.T) {
	catalog := &catalogCountingDiscoveries{}
	builder := aBuilderRefreshingEvery(10*time.Millisecond, time.Hour)
	request := ToolCatalogRequest{RecordCatalog: catalog, RequesterEmail: "member1@example.com"}

	if descriptors := builder.discoveredRecordTools(request); len(descriptors) != 1 {
		t.Fatalf("the first turn found %d record tools, want one", len(descriptors))
	}
	deadline := time.Now().Add(2 * time.Second)
	for catalog.discoveries.Load() < 3 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if catalog.discoveries.Load() < 3 {
		t.Fatalf("the catalog was discovered %d times in the background, want it kept warm", catalog.discoveries.Load())
	}
	discoveriesBeforeTheTurn := catalog.discoveries.Load()
	if descriptors := builder.discoveredRecordTools(request); len(descriptors) != 1 {
		t.Fatalf("a later turn found %d record tools, want one", len(descriptors))
	}
	if catalog.discoveries.Load() > discoveriesBeforeTheTurn+1 {
		t.Fatal("a later turn waited for a discovery while a warm catalog was kept")
	}
}

func TestACatalogNobodyAsksForStopsBeingRefreshed(t *testing.T) {
	catalog := &catalogCountingDiscoveries{}
	builder := aBuilderRefreshingEvery(10*time.Millisecond, 0)
	builder.discoveredRecordTools(ToolCatalogRequest{RecordCatalog: catalog, RequesterEmail: "member1@example.com"})

	time.Sleep(100 * time.Millisecond)

	if discoveries := catalog.discoveries.Load(); discoveries != 1 {
		t.Fatalf("a catalog nobody asked for again was discovered %d times, want only the turn's own", discoveries)
	}
}
