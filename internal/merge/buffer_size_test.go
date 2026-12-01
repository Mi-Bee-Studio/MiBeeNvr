package merge

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestBufferSizeFor(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		override int64
		totalMem int64
		want     int
	}{
		{"explicit budget wins", 2 << 20, 8 << 30, 2 << 20},
		{"explicit budget on small host", 1 << 20, 512 << 20, 1 << 20},
		{"legacy 4 MiB at 1.5 GiB", 0, 1536 << 20, 4 << 20},
		{"legacy 1 MiB below 1.5 GiB", 0, (1536 << 20) - 1, 1 << 20},
		{"legacy on tiny host", 0, 256 << 20, 1 << 20},
		{"unknown memory stays conservative", 0, 0, 1 << 20},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, bufferSizeFor(tc.override, tc.totalMem))
		})
	}
}
