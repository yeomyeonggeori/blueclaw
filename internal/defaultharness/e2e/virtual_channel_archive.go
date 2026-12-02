//go:build !nobundledharness

package e2e

import "strings"

const (
	virtualChannelArchiveToolName = "channel_archive"
	virtualChannelRestoreToolName = "channel_restore"
)

const virtualChannelArchiveRefusal = "only an owner of the channel or a company administrator may archive, restore or delete it"

type virtualMessengerChannel struct {
	ID                 string
	Name               string
	IsArchived         bool
	IsOwnedByRequester bool
}

var virtualMessengerChannels = []virtualMessengerChannel{
	{ID: "virtual-channel-1", Name: "announcements", IsOwnedByRequester: true},
	{ID: "virtual-channel-2", Name: "all-hands"},
	{ID: "virtual-channel-3", Name: "last-event", IsArchived: true, IsOwnedByRequester: true},
}

func virtualChannelArchiveResponse(toolName string, requestBody []byte) string {
	channelHint := strings.TrimLeft(strings.TrimSpace(stringValue(virtualCapabilityInput(requestBody)["channelHint"])), "#")
	isRestoring := toolName == virtualChannelRestoreToolName
	for _, channel := range virtualMessengerChannels {
		if channel.IsArchived != isRestoring || (channel.ID != channelHint && channel.Name != channelHint) {
			continue
		}
		if !channel.IsOwnedByRequester {
			return virtualChannelArchiveRefused(toolName)
		}
		result := map[string]any{"channelID": channel.ID, "channelName": channel.Name}
		return virtualCapabilityChangeSuccess(toolName, "channel", "updated", []string{channel.ID}, result)
	}
	return virtualCapabilityNotFound(toolName, "channel")
}

func virtualChannelArchiveRefused(toolName string) string {
	return virtualCapabilityJSON(map[string]any{
		"provider":        "virtual",
		"selectedBackend": "device",
		"toolName":        toolName,
		"outcome":         "failed",
		"status":          "error",
		"isError":         true,
		"content":         virtualChannelArchiveRefusal,
		"message":         virtualChannelArchiveRefusal,
		"errorCode":       "channel_change_refused",
		"failureStage":    "channel_change",
		"result":          map[string]any{"errorCode": "channel_change_refused", "failureStage": "channel_change", "message": virtualChannelArchiveRefusal},
	})
}
