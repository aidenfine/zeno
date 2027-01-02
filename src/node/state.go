package node

import (
	cryptorand "crypto/rand"
	"encoding/binary"
	"errors"
	"math/rand"
	"sync"
	"time"
	"zeno/src/utils"
)

type electionRole uint8

const (
	follower electionRole = iota
	candidate
	leader
)

// State for each node, helps with electing a new leader.
// TODO: not all node can be a candiate for a electon. A node becomes a canidate only if it hasnt recived connection?
type NodeState struct {
	changed     chan struct{}
	electionMu  sync.Mutex
	id          uint64
	role        electionRole
	votedFor    uint64 // zero means no vote in the current term
	currentTerm uint64 // CurrentTerm is what term the node is on.
	leaderId    uint64

	commandsMu       sync.Mutex
	commands         []utils.Message
	prevCommandIndex int
	prevCommandTerm  uint64
	// leaderCommitIndex int // what index has been received by majority

	heartbeatMu       sync.Mutex
	heartbeatTimeout  time.Duration
	heartbeatDeadline time.Time
}

func NewNodeState(interval time.Duration) *NodeState {
	s := &NodeState{changed: make(chan struct{}), heartbeatTimeout: 2 * interval}
	for s.id == 0 {
		var id [8]byte
		cryptorand.Read(id[:])
		s.id = binary.BigEndian.Uint64(id[:])
	}
	s.renewHeartbeat()
	return s
}

func (s *NodeState) renewHeartbeat() {
	s.heartbeatMu.Lock()
	defer s.heartbeatMu.Unlock()
	randomInterval, _ := s.randomizedTimeout(s.heartbeatTimeout*3/4, s.heartbeatTimeout)
	s.heartbeatDeadline = time.Now().Add(randomInterval)
}

func (s *NodeState) heartbeatValidAt(now time.Time) bool {
	s.heartbeatMu.Lock()
	defer s.heartbeatMu.Unlock()
	return now.Before(s.heartbeatDeadline)
}

// generates a random time.Duration between a min and max value
func (s *NodeState) randomizedTimeout(min, max time.Duration) (time.Duration, error) {
	if min >= max {
		return time.Second, errors.New("min cannot be greater than max")
	}

	interval := min + time.Duration(rand.Int63n(int64(max-min)+1)) // include max value
	return interval, nil

}

// transition is called with electionMu held.
func (s *NodeState) transition(role electionRole, term, leaderID uint64) {
	if s.role == role && s.currentTerm == term && s.leaderId == leaderID {
		return
	}
	if term > s.currentTerm {
		s.votedFor = 0
	}
	s.role, s.currentTerm, s.leaderId = role, term, leaderID
	close(s.changed)
	s.changed = make(chan struct{})
}

// TODO: this will need to be expanded to handle compression so messages slice doesnt become too large. We could bound this then store in
// memory and some on disk???
func (s *NodeState) appendMessage(command utils.Message) {
	s.commandsMu.Lock()
	defer s.commandsMu.Unlock()

	s.prevCommandIndex = len(s.commands) // assuming the next index will offset the -1
	s.prevCommandTerm = s.currentTerm
	s.commands = append(s.commands, command)

}
