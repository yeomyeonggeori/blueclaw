package capability

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"testing"
)

func TestTheAnswerersAreTheOnesTheProtocolDeclares(t *testing.T) {
	written, errorValue := os.ReadFile(filepath.Join("..", "..", "protocol", "src", "capability.ts"))
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	enumBlock := regexp.MustCompile(`(?s)export enum CapabilityAnsweredBy \{(.*?)\}`).FindSubmatch(written)
	if enumBlock == nil {
		t.Fatal("protocol/src/capability.ts declares no CapabilityAnsweredBy")
	}
	declared := []string{}
	for _, match := range regexp.MustCompile(`= '([^']+)'`).FindAllSubmatch(enumBlock[1], -1) {
		declared = append(declared, string(match[1]))
	}
	answerers := []string{AnsweredByRecord, AnsweredByCompany, AnsweredByLocal, AnsweredByExternal}
	sort.Strings(declared)
	sort.Strings(answerers)
	if !reflect.DeepEqual(declared, answerers) {
		t.Fatalf("protocol/src/capability.ts declares %v, and the runtime reads %v", declared, answerers)
	}
}
