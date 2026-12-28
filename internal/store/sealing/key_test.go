package sealing

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func keyOf(t *testing.T, letter string) Key {
	t.Helper()
	key, errorValue := NewKey([]byte(strings.Repeat(letter, MinimumSecretBytes)))
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	return key
}

func TestSealingTheSameWordsTwiceLeavesNoSignTheyMatch(t *testing.T) {
	key := keyOf(t, "a")
	if bytes.Equal(key.seal([]byte("words")), key.seal([]byte("words"))) {
		t.Fatal("two seals of the same words are equal")
	}
}

func TestASealOpensOnlyWithItsKeyAndUnchanged(t *testing.T) {
	sealed := keyOf(t, "a").seal([]byte("words"))
	if opened, errorValue := keyOf(t, "a").open(sealed); errorValue != nil || string(opened) != "words" {
		t.Fatalf("opened %q with error %v", opened, errorValue)
	}
	if _, errorValue := keyOf(t, "b").open(sealed); !errors.Is(errorValue, ErrSealedWithAnotherKey) {
		t.Fatalf("another key answered %v", errorValue)
	}
	changed := bytes.Clone(sealed)
	changed[len(sealedPrefix)] ^= 1
	if _, errorValue := keyOf(t, "a").open(changed); errorValue == nil {
		t.Fatal("a changed seal opened")
	}
}

func TestADocumentKeepsOnlyItsKindReadable(t *testing.T) {
	key := keyOf(t, "a")
	stored, errorValue := key.sealDocument(Document{Content: []byte(`{"kind":"decision","answer":"words"}`), Kind: "decision"})
	if errorValue != nil {
		t.Fatal(errorValue)
	}
	text := fmt.Sprint(stored)
	if strings.Contains(text, "words") || !strings.Contains(text, `"kind":"decision"`) {
		t.Fatalf("stored %s", text)
	}
	if opened, errorValue := key.opened(text); errorValue != nil || opened != `{"kind":"decision","answer":"words"}` {
		t.Fatalf("opened %v with error %v", opened, errorValue)
	}
}

func TestAKeyTooShortOrMisspelledIsRefused(t *testing.T) {
	if _, errorValue := NewKey([]byte("short")); errorValue == nil {
		t.Fatal("a short key was accepted")
	}
	if _, errorValue := KeyFromText("not base64!"); errorValue == nil {
		t.Fatal("a key that is not base64 was accepted")
	}
	if key, errorValue := KeyFromText(""); errorValue != nil || key.IsPresent() {
		t.Fatalf("no key answered %v", errorValue)
	}
}
