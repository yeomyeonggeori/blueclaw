package sealing

import (
	"crypto/sha256"
	"database/sql/driver"
)

type Text string

type Bytes []byte

func (content Bytes) Value() (driver.Value, error) {
	return []byte(content), nil
}

type Document struct {
	Content []byte
	Kind    string
}

func (document Document) Value() (driver.Value, error) {
	if document.Content == nil {
		return nil, nil
	}
	return string(document.Content), nil
}

type Digest [sha256.Size]byte

func DigestOf(content []byte) Digest {
	return sha256.Sum256(content)
}

func (digest Digest) Value() (driver.Value, error) {
	return digest[:], nil
}

type PartHash string

func PartHashes(hashes []string) []PartHash {
	marked := make([]PartHash, len(hashes))
	for index, hash := range hashes {
		marked[index] = PartHash(hash)
	}
	return marked
}
