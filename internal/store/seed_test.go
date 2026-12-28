package store

import (
	"strings"
	"testing"
)

func TestInvalidHashes(t *testing.T) {
	h := strings.Repeat("a", 64)
	for _, v := range []string{"", h[:63], strings.Repeat("z", 64), strings.ToUpper(h)} {
		if Seed(t.Context(), nil, h, v) == nil {
			t.Fatal("accepted invalid or duplicate hash")
		}
	}
}
