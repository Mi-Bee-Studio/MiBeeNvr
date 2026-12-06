package recorder

import (
	"testing"
)

func TestRTPClockJumpCounter(t *testing.T) {
	if RTPClockJumpCount("cam-unknown") != 0 {
		t.Fatalf("unknown camera should read 0")
	}
	RecordRTPClockJump("cam-x")
	RecordRTPClockJump("cam-x")
	RecordRTPClockJump("cam-x")
	if got := RTPClockJumpCount("cam-x"); got != 3 {
		t.Fatalf("cam-x = %d, want 3", got)
	}
	if RTPClockJumpCount("cam-other") != 0 {
		t.Fatalf("counter leaked across cameras")
	}
}
