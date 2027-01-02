package node

import (
	"context"
	"errors"
	"time"
	pb "zeno/proto"
	"zeno/src/handler"
	"zeno/src/logger"
	"zeno/src/replication"
	"zeno/src/resp"
	"zeno/src/utils"

	"github.com/aidenfine/flog"
)

type NodeServer struct {
	pb.UnimplementedNodeServiceServer
	pb.UnimplementedElectionServiceServer
	NodeState        *NodeState // NodeState struct
	electionDeadline time.Time  // time til election will be timed out
	ElectionTimeout  time.Duration
}

func (s *NodeServer) Heartbeat(ctx context.Context, req *pb.NodeHeartbeatRequest) (*pb.NodeHeartbeatResponse, error) {
	s.NodeState.renewHeartbeat()
	return &pb.NodeHeartbeatResponse{Response: "OK"}, nil
}

// TODO: update the nodes state based on the election vote
// handle all other syncing
func (s *NodeServer) ElectionRequest(ctx context.Context, req *pb.RequestVote) (*pb.RequestVoteResponse, error) {
	state := s.NodeState
	state.electionMu.Lock()
	defer state.electionMu.Unlock()
	if req.Term > state.currentTerm {
		state.transition(follower, req.Term, 0)
	}
	granted := req.Term == state.currentTerm && req.NodeId != 0 && (state.votedFor == 0 || state.votedFor == req.NodeId)
	if granted {
		state.renewHeartbeat()
		state.votedFor = req.NodeId
	}
	return &pb.RequestVoteResponse{Term: state.currentTerm, VoteGranted: granted}, nil
}

func (s *NodeServer) ForwardCommand(ctx context.Context, req *pb.ForwardCommandRequestV2) (*pb.ForwardCommandResponseV2, error) {
	s.NodeState.electionMu.Lock()
	term := s.NodeState.currentTerm
	s.NodeState.electionMu.Unlock()
	logger.Log.Info("received command", flog.String("type", req.Command), flog.Array("command", req.Args), "node state term", term, "args FROM REQ", req.Args)
	handlerFunc, ok := handler.Handlers[req.Command]
	if !ok {
		return &pb.ForwardCommandResponseV2{
				Term:          term,
				Sucess:        false,
				ConflictIndex: 0,
				ConflictTerm:  0,
			},
			nil
	}

	args := make([]resp.Value, len(req.Args))
	for i, a := range req.Args {
		args[i] = resp.Value{Type: "bulk", Bulk: a}
	}

	_ = handlerFunc(args)
	message := utils.Message{
		Command: req.Command,
		Args:    args,
	}

	s.NodeState.appendMessage(message) // append message to message state to track all messages

	// at this point we assume nothing went wrong?
	return &pb.ForwardCommandResponseV2{
		Term:          term,
		Sucess:        true,
		ConflictIndex: 0,
		ConflictTerm:  0,
	}, nil
}

func (s *NodeServer) HasLeaderSentHeartbeat() bool {
	return s.NodeState.heartbeatValidAt(time.Now())
}

// ShouldRequestElection starts a round when the candidate deadline permits it.
func (s *NodeServer) ShouldRequestElection() (*pb.RequestVote, bool) {
	state := s.NodeState
	state.electionMu.Lock()
	defer state.electionMu.Unlock()
	if state.role == leader || state.heartbeatValidAt(time.Now()) {
		return nil, false
	}
	now := time.Now()
	if state.role == candidate && now.Before(s.electionDeadline) {
		logger.Log.Info("election has been requested already still waiting", "deadline", s.electionDeadline, "current time", time.Now())
		return &pb.RequestVote{}, false
	}

	timeout, _ := state.randomizedTimeout(s.ElectionTimeout, 2*s.ElectionTimeout)
	s.electionDeadline = now.Add(timeout)
	state.transition(candidate, state.currentTerm+1, 0)
	state.votedFor = state.id

	logger.Log.Info("node state after requesting vote", "deadline", s.electionDeadline, "node state current term", s.NodeState.currentTerm)

	return &pb.RequestVote{
		Term:         s.NodeState.currentTerm,
		NodeId:       state.id,
		LastLogIndex: 0,
		LastLogTerm:  s.NodeState.currentTerm - 1,
	}, true
}

func (s *NodeServer) ProcessElection(term uint64, results map[string]replication.VoteResult) error {
	state := s.NodeState
	state.electionMu.Lock()
	defer state.electionMu.Unlock()
	totalNodes := 1        // at least itself will always be up if this code is running.
	totalVotesGranted := 1 // the candidate voted for itself
	for _, resp := range results {
		if resp.Err != nil || resp.Response == nil {
			continue
		}
		totalNodes++ // node is considered up and didnt error, we must count the vote
		if resp.Response.Term > state.currentTerm {
			state.transition(follower, resp.Response.Term, 0)
		}
		if resp.Response.Term == term && resp.Response.VoteGranted {
			totalVotesGranted++
		}
	}

	logger.Log.Info("PROCESSING ELECTION", "total nodes", totalNodes, "totalVotesGranted", totalVotesGranted)
	if state.role == candidate && state.currentTerm == term && (totalNodes/2) < totalVotesGranted {
		state.transition(leader, term, state.id)
		return nil
	}

	return errors.New("node did not get enough votes, election has failed")

}
