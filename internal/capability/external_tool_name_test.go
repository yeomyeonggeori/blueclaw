package capability

import "testing"

func TestAToolIsExternalExactlyWhenItsNameCarriesTheServerThatPublishedIt(t *testing.T) {
	for toolName, isExpected := range map[string]bool{
		ExternalToolNamePrefix("calendar") + "list_events": true,
		"calendar__":  false,
		"__list":      false,
		"event_list":  false,
		"memory_note": false,
		"":            false,
	} {
		if IsExternalToolName(toolName) != isExpected {
			t.Errorf("IsExternalToolName(%q) = %v", toolName, !isExpected)
		}
	}
}
