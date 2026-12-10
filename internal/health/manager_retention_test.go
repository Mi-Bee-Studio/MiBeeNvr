package health

// manager_retention_test.go — stream_anomaly 事件跨开机保留（#83 诉求②）：
// 开机清理从「全量清空」降级为保留窗（只删超 7 天的旧行），历史可回答
// 「异常从什么时候开始」。

import (
	"context"
	"testing"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
	"github.com/stretchr/testify/require"
)

func TestManagerStartRetainsStreamAnomalyHistory(t *testing.T) {
	store := &mockStorage{}
	m := NewManager(newTestManagerConfig(), store)

	ctx := context.Background()
	require.NoError(t, m.Start(ctx))
	t.Cleanup(m.Stop)

	types, befores := store.deletionCalls(t)
	require.Len(t, types, 1, "exactly one startup cleanup pass")
	require.Equal(t, string(model.HealthEventStreamAnomaly), types[0])

	// 清理水位是「7 天前」，不是 now——现在与历史事件都保留。
	require.WithinDuration(t,
		time.Now().Add(-streamAnomalyRetention), befores[0], time.Hour)
}
