package node

import (
	"testing"
	"time"
)

func TestHeartbeatDeadline(t *testing.T) {
	const interval = 5 * time.Second
	before := time.Now()
	s := NewNodeState(interval)
	if !s.heartbeatValidAt(before.Add(interval)) || s.heartbeatValidAt(time.Now().Add(2*interval)) {
		t.Fatal("startup grace should last two heartbeat intervals")
	}

	// Model a heartbeat arriving six seconds into the startup window.
	s.heartbeatDeadline = time.Now().Add(4 * time.Second)
	oldDeadline := s.heartbeatDeadline
	s.renewHeartbeat()
	if !s.heartbeatValidAt(oldDeadline) || s.heartbeatValidAt(time.Now().Add(2*interval)) {
		t.Fatal("a heartbeat should renew the two-interval deadline")
	}
}
