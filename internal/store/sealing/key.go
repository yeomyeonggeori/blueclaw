package sealing

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
)

const (
	MinimumSecretBytes = 32
	sealedPrefix       = "sealed.v1."
	contentPurpose     = "blueclaw content"
	digestPurpose      = "blueclaw digest"
)

var ErrSealedWithAnotherKey = errors.New("this content was sealed with a different key")

type Key struct {
	content cipher.AEAD
	digest  []byte
}

func NewKey(secret []byte) (Key, error) {
	if len(secret) < MinimumSecretBytes {
		return Key{}, fmt.Errorf("a content key needs at least %d bytes, and this one has %d", MinimumSecretBytes, len(secret))
	}
	contentKey, errorValue := hkdf.Key(sha256.New, secret, nil, contentPurpose, sha256.Size)
	if errorValue != nil {
		return Key{}, errorValue
	}
	digestKey, errorValue := hkdf.Key(sha256.New, secret, nil, digestPurpose, sha256.Size)
	if errorValue != nil {
		return Key{}, errorValue
	}
	block, errorValue := aes.NewCipher(contentKey)
	if errorValue != nil {
		return Key{}, errorValue
	}
	content, errorValue := cipher.NewGCMWithRandomNonce(block)
	if errorValue != nil {
		return Key{}, errorValue
	}
	return Key{content: content, digest: digestKey}, nil
}

func KeyFromText(encoded string) (Key, error) {
	if encoded == "" {
		return Key{}, nil
	}
	secret, errorValue := base64.StdEncoding.DecodeString(encoded)
	if errorValue != nil {
		return Key{}, fmt.Errorf("a content key is written in base64: %w", errorValue)
	}
	return NewKey(secret)
}

func (key Key) IsPresent() bool {
	return key.content != nil
}

func (key Key) seal(content []byte) []byte {
	if len(content) == 0 {
		return content
	}
	sealed := key.content.Seal(nil, nil, content, nil)
	return base64.RawURLEncoding.AppendEncode([]byte(sealedPrefix), sealed)
}

func (key Key) sealDocument(document Document) (any, error) {
	if document.Content == nil {
		return nil, nil
	}
	if bytes.Equal(document.Content, []byte("{}")) {
		return "{}", nil
	}
	stored, errorValue := json.Marshal(sealedDocument{Kind: document.Kind, Sealed: string(key.seal(document.Content))})
	return string(stored), errorValue
}

type sealedDocument struct {
	Kind   string `json:"kind,omitempty"`
	Sealed string `json:"sealed"`
}

func (key Key) open(stored []byte) ([]byte, error) {
	if bytes.HasPrefix(stored, []byte(sealedPrefix)) {
		return key.openContent(stored)
	}
	if !bytes.HasPrefix(stored, []byte("{")) || !bytes.Contains(stored, []byte(sealedPrefix)) {
		return stored, nil
	}
	var document sealedDocument
	if json.Unmarshal(stored, &document) != nil || !bytes.HasPrefix([]byte(document.Sealed), []byte(sealedPrefix)) {
		return stored, nil
	}
	return key.openContent([]byte(document.Sealed))
}

func (key Key) openContent(stored []byte) ([]byte, error) {
	sealed, errorValue := base64.RawURLEncoding.AppendDecode(nil, stored[len(sealedPrefix):])
	if errorValue != nil {
		return nil, fmt.Errorf("decode sealed content: %w", errorValue)
	}
	content, errorValue := key.content.Open(nil, nil, sealed, nil)
	if errorValue != nil {
		return nil, ErrSealedWithAnotherKey
	}
	return content, nil
}

func (key Key) digestOf(content []byte) []byte {
	keyed := hmac.New(sha256.New, key.digest)
	keyed.Write(content)
	return keyed.Sum(nil)
}
