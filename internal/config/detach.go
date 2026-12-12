package config

import (
	"bytes"
	"fmt"
	"strings"
)

// DetachKey is the key the attach client watches its input for.
type DetachKey struct {
	seqs [][]byte
}

var defaultDetachKey = mustParseDetachKey("ctrl-]")

// ParseDetachKey accepts ctrl-<c> for c in a-z, @, [, \, ], ^ and _.
func ParseDetachKey(s string) (DetachKey, error) {
	rest, ok := strings.CutPrefix(strings.ToLower(s), "ctrl-")
	if !ok || len(rest) != 1 || !strings.Contains("abcdefghijklmnopqrstuvwxyz@[\\]^_", rest) {
		return DetachKey{}, fmt.Errorf("detach_key %q: want ctrl-<key>, e.g. ctrl-]", s)
	}
	c := rest[0]
	ctrl := c & 0x1f
	// Terminals using the kitty keyboard protocol send CSI <codepoint>;5u instead.
	return DetachKey{seqs: [][]byte{{ctrl}, fmt.Appendf(nil, "\x1b[%d;5u", c)}}, nil
}

func mustParseDetachKey(s string) DetachKey {
	k, err := ParseDetachKey(s)
	if err != nil {
		panic(err)
	}
	return k
}

// Find returns the index and length of the first detach key in p, or -1, 0.
func (k DetachKey) Find(p []byte) (int, int) {
	at, n := -1, 0
	for _, seq := range k.seqs {
		if i := bytes.Index(p, seq); i >= 0 && (at < 0 || i < at) {
			at, n = i, len(seq)
		}
	}
	return at, n
}
