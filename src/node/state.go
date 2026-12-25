package node

import "zeno/src/utils"

// State for each node, helps with electing a new leader.
type NodeState struct {
	currentTerm       uint64 // CurrentTerm is what term the node is on.
	leaderId          uint64
	commands          []utils.Message
	prevCommandIndex  int
	prevCommandTerm   uint64
	lastHeartbeat     int64 // last heartbeat (in seconds) will reset to zero once gets a hearbeat messsage
	leaderCommitIndex int   // what index has been received by majority
}

// NewStateState simply returns a new empty node state.
func NewNodeState() *NodeState {
	return &NodeState{currentTerm: 0, lastHeartbeat: 0}
}
