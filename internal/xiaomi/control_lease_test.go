// SPDX-License-Identifier: MIT

package xiaomi

import (
	"encoding/binary"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestXiaomiControlLeaseDialsAndReuses(t *testing.T) {
	t.Helper()
	var dials atomic.Int32
	client, mock := newTestMISSClient()
	rec := &XiaomiRecorder{
		cfg: XiaomiRecorderConfig{
			ControlDial: func() (*MISSClient, error) {
				dials.Add(1)
				return client, nil
			},
		},
		controlLease: 4 * time.Second,
	}
	defer rec.closeControlClient()

	require.NoError(t, rec.MotorControl("left", 5))
	require.Equal(t, int32(1), dials.Load())
	cmd, data, ok := mock.lastWrittenCmd()
	require.True(t, ok)
	require.Equal(t, uint32(missCmdEncoded), cmd)
	decoded, err := Decode(data, client.key)
	require.NoError(t, err)
	require.Equal(t, uint32(missCmdMotorReq), binary.BigEndian.Uint32(decoded))
	require.Equal(t, `{"operation":1}`, string(decoded[4:]))

	require.NoError(t, rec.MotorControl("right", 5))
	require.Equal(t, int32(1), dials.Load(), "active lease must reuse control session")

	rec.controlMu.Lock()
	rec.controlExpiry = time.Now().Add(-time.Second)
	rec.controlMu.Unlock()
	require.NoError(t, rec.MotorControl("up", 5))
	require.Equal(t, int32(2), dials.Load(), "expired lease must redial")
}
