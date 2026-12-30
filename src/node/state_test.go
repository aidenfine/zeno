package node

import (
	"strconv"
	"testing"
	"time"
	pb "zeno/proto"
	"zeno/src/replication"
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

func TestVoteOncePerTerm(t *testing.T) {
	a, b := NewNodeState(time.Second), NewNodeState(time.Second)
	if a.id == 0 || b.id == 0 || a.id == b.id {
		t.Fatal("expected distinct nonzero IDs")
	}
	s := &NodeServer{NodeState: a}
	a.currentTerm, a.votedFor, a.role = 2, a.id, candidate
	for _, tc := range []struct {
		term, id, wantTerm uint64
		grant              bool
	}{
		{1, b.id, 2, false}, {2, b.id, 2, false}, {3, b.id, 3, true}, {3, b.id, 3, true}, {3, a.id, 3, false},
	} {
		r, err := s.ElectionRequest(t.Context(), &pb.RequestVote{Term: tc.term, NodeId: tc.id})
		if err != nil || r.Term != tc.wantTerm || r.VoteGranted != tc.grant {
			t.Fatalf("request %+v got %v, %v", tc, r, err)
		}
	}
	if a.role != follower {
		t.Fatal("expected follower after higher term")
	}
}

func TestConcurrentCandidatesOnlyOneGetsVote(t *testing.T) {
	server := &NodeServer{NodeState: NewNodeState(time.Second)}
	start := make(chan struct{})
	results := make(chan bool, 2)
	for _, id := range []uint64{1, 2} {
		go func() {
			<-start
			reply, err := server.ElectionRequest(t.Context(), &pb.RequestVote{Term: 1, NodeId: id})
			if err != nil {
				t.Errorf("candidate %d: %v", id, err)
			}
			results <- reply.GetVoteGranted()
		}()
	}
	close(start)
	first, second := <-results, <-results
	if first == second {
		t.Fatalf("expected exactly one grant, got %t and %t", first, second)
	}
}

func TestElectionRetryStartsNewTerm(t *testing.T) {
	state := NewNodeState(time.Second)
	state.heartbeatDeadline = time.Time{}
	server := &NodeServer{NodeState: state, ElectionTimeout: time.Second}
	for term := uint64(1); term <= 2; term++ {
		before := time.Now()
		req, started := server.ShouldRequestElection()
		if !started || req.Term != term || req.NodeId != state.id || state.votedFor != state.id {
			t.Fatalf("expected self-vote in term %d, got request %v", term, req)
		}
		deadline := server.electionDeadline
		if deadline.Before(before.Add(time.Second)) || deadline.After(time.Now().Add(2*time.Second)) {
			t.Fatalf("unexpected election deadline %v", deadline)
		}
		if _, started := server.ShouldRequestElection(); started || state.currentTerm != term || server.electionDeadline != deadline {
			t.Fatal("active election changed before its deadline")
		}
		server.electionDeadline = before
	}
}

func TestElectionCountsLocalVote(t *testing.T) {
	for _, tc := range []struct {
		name  string
		peers []bool
		want  bool
	}{
		{"single member", nil, true}, {"two members without majority", []bool{false}, false}, {"majority of three", []bool{true, false}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := NewNodeState(time.Second)
			state.heartbeatDeadline = time.Time{}
			server := &NodeServer{NodeState: state, ElectionTimeout: time.Second}
			req, ok := server.ShouldRequestElection()
			if !ok {
				t.Fatal("expected election")
			}
			results := map[string]replication.VoteResult{}
			for i, yes := range tc.peers {
				results[strconv.Itoa(i)] = replication.VoteResult{Response: &pb.RequestVoteResponse{Term: req.Term, VoteGranted: yes}}
			}
			err := server.ProcessElection(req.Term, results)
			if (err == nil) != tc.want || (state.role == leader && state.leaderId == state.id) != tc.want {
				t.Fatalf("elected=%v, error=%v", state.role == leader, err)
			}
		})
	}
}

func TestRandomizedTimeout(t *testing.T) {
	const min = 5 * time.Second
	const max = min + 3*time.Nanosecond
	var state NodeState
	seen := make(map[time.Duration]bool)
	for range 512 {
		delay, err := state.randomizedTimeout(min, max)
		if err != nil || delay < min || delay > max {
			t.Fatalf("randomizedTimeout(%v, %v) returned %v, %v", min, max, delay, err)
		}
		seen[delay] = true
	}
	for delay := min; delay <= max; delay++ {
		if !seen[delay] {
			t.Errorf("never sampled %v in 512 draws", delay)
		}
	}
	for _, upper := range []time.Duration{min, min - time.Nanosecond} {
		if _, err := state.randomizedTimeout(min, upper); err == nil {
			t.Errorf("expected error for bounds [%v, %v]", min, upper)
		}
	}
}
