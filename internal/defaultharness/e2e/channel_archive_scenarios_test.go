//go:build !nobundledharness

package e2e

import (
	"context"
	"testing"
)

func TestChannelArchiveScenarios(t *testing.T) {
	scenarios := map[string]func(string) VirtualSessionScenario{
		"archives a channel its owner names":          ChannelArchiveAcceptanceScenario,
		"says why when the requester is not an owner": ChannelArchiveRefusedForANonOwnerScenario,
		"restores an archived channel":                ChannelRestoreAcceptanceScenario,
	}
	for name, scenario := range scenarios {
		t.Run(name, func(t *testing.T) {
			if _, errorValue := RunVirtualSession(context.Background(), scenario(t.TempDir())); errorValue != nil {
				t.Fatal(errorValue)
			}
		})
	}
}
