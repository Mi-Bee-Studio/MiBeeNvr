package peer

import (
	"testing"
	"time"
)

// 2026-12-27：M5→信令 TCP 偶发 i/o timeout / broken pipe，常驻出向连接在
// connect_request 握手窗口抖断。不变量：读超时至少容纳 4 个心跳周期
// （容忍连续 2-3 次丢 ping/pong 或短时 TCP 阻塞），心跳周期 ≤10s。
func TestKeepaliveResilienceBudget(t *testing.T) {
	ka := currentKeepaliveInterval()
	ro := DefaultReadTimeout
	if ka > 10*time.Second {
		t.Fatalf("keepalive=%v too slow for NAT idle timeout", ka)
	}
	if ro < 4*ka {
		t.Fatalf("read timeout %v < 4*keepalive %v: one stalled TCP segment kills link", ro, 4*ka)
	}
}
