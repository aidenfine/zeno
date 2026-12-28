package node

import (
	"sync"
	"time"

	"zeno/src/utils"
)

// State for each node, helps with electing a new leader.
// TODO: not all node can be a candiate for a electon. A node becomes a canidate only if it hasnt recived connection?
type NodeState struct {
	currentTerm       uint64 // CurrentTerm is what term the node is on.
	leaderId          uint64
	commands          []utils.Message
	prevCommandIndex  int
	prevCommandTerm   uint64
	heartbeatMu       sync.Mutex
	heartbeatTimeout  time.Duration
	heartbeatDeadline time.Time
	leaderCommitIndex int // what index has been received by majority
}

func NewNodeState(interval time.Duration) *NodeState {
	s := &NodeState{heartbeatTimeout: 2 * interval}
	s.renewHeartbeat()
	return s
}

func (s *NodeState) renewHeartbeat() {
	s.heartbeatMu.Lock()
	defer s.heartbeatMu.Unlock()
	s.heartbeatDeadline = time.Now().Add(s.heartbeatTimeout)
}

func (s *NodeState) heartbeatValidAt(now time.Time) bool {
	s.heartbeatMu.Lock()
	defer s.heartbeatMu.Unlock()
	return now.Before(s.heartbeatDeadline)
}
