package health

// collector_adaptive_idr_test.go — IDR 自画像（#83 诉求②的检测面）：长 GOP
// 相机（机队常见 3-5min GOP）不再被全局 max_idr_interval 永久误报。规则：
// 仅当当前 IDR 间隔超过 max(配置上限, 2×自身近期 P90 间隔) 才算异常——
// 只放宽不收紧；样本不足（冷启动）时完全走配置上限，真卡死仍在
// 2×P90 窗口后命中。

import (
	"testing"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/model"
	"github.com/stretchr/testify/require"
)

// seedIDRHistory drives the real warmup path: ten CheckAndReset rounds, each
// seeing a newer lastIDR 25s apart — nine 25s samples (P90=25s → adaptive
// cap 50s). Warmup rounds legitimately emit anomalies (idle vs the 30s
// configured cap); returns the event count for the caller to snapshot.
func seedIDRHistory(t *testing.T, c *StreamStatsCollector, events *[]model.HealthEvent) int {
	t.Helper()
	cs := c.getOrCreateStats("cam-1")
	base := time.Now().Add(-10 * 25 * time.Second)
	for i := 1; i <= 10; i++ {
		cs.lastIDRTime.Store(base.Add(time.Duration(i) * 25 * time.Second))
		c.CheckAndReset()
	}
	return len(getCollectorEvents(t, events))
}

func TestCollectorIDRAdaptiveBaselineToleratesLongGOP(t *testing.T) {
	c, events := newCollector(t, 1*time.Second)
	c.maxIDRInterval = 30 * time.Second

	before := seedIDRHistory(t, c, events)
	cs := c.getOrCreateStats("cam-1")

	// 40s 无 IDR：超过配置上限 30s，但在自适应上限 50s 内——不得新增事件
	// （修前这里必报「IDR interval too long」，正是 3-5min GOP 机队的常态）。
	cs.lastIDRTime.Store(time.Now().Add(-40 * time.Second))
	c.CheckAndReset()
	time.Sleep(5 * time.Millisecond)
	c.CheckAndReset()
	require.Equal(t, before, len(getCollectorEvents(t, events)),
		"40s idle must not trip the adaptive baseline")

	// 55s 无 IDR：超过 2×P90=50s——真卡死仍然命中。
	cs.lastIDRTime.Store(time.Now().Add(-55 * time.Second))
	c.CheckAndReset()
	time.Sleep(5 * time.Millisecond)
	c.CheckAndReset()
	after := getCollectorEvents(t, events)
	require.Greater(t, len(after), before, "55s idle must be flagged")
	require.Equal(t, "IDR interval too long", after[len(after)-1].Message)
	require.Equal(t, string(model.HealthEventStreamAnomaly), after[len(after)-1].EventType)
}

func TestCollectorIDRColdStartUsesConfiguredCap(t *testing.T) {
	c, events := newCollector(t, 1*time.Second)
	c.maxIDRInterval = 30 * time.Second

	// 冷启动（无自画像样本）：31s 即报——配置上限是唯一防线，不被放宽。
	cs := c.getOrCreateStats("cam-1")
	cs.lastIDRTime.Store(time.Now().Add(-31 * time.Second))
	c.CheckAndReset()
	time.Sleep(5 * time.Millisecond)
	c.CheckAndReset()

	found := false
	for _, e := range getCollectorEvents(t, events) {
		if e.Message == "IDR interval too long" {
			found = true
		}
	}
	require.True(t, found, "cold start must keep the configured cap")
}

func TestCollectorIDRAdaptiveNeverTightens(t *testing.T) {
	c, events := newCollector(t, 1*time.Second)
	c.maxIDRInterval = 30 * time.Second

	// 短 GOP 相机（2s 历史画像）：自适应上限 = max(30s, 4s) = 30s——
	// 自画像只能放宽，不收紧配置上限。
	c.mu.Lock()
	for i := 0; i < 12; i++ {
		c.idrSamples["cam-1"] = append(c.idrSamples["cam-1"], 2*time.Second)
	}
	c.prevIDR["cam-1"] = time.Now().Add(-2 * time.Second)
	c.mu.Unlock()

	cs := c.getOrCreateStats("cam-1")
	cs.lastIDRTime.Store(time.Now().Add(-31 * time.Second))
	c.CheckAndReset()
	time.Sleep(5 * time.Millisecond)
	c.CheckAndReset()

	found := false
	for _, e := range getCollectorEvents(t, events) {
		if e.Message == "IDR interval too long" {
			found = true
		}
	}
	require.True(t, found, "short-GOP camera must keep the configured cap")
}
