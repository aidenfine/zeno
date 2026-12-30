package node

import (
	"context"
	"time"
	pb "zeno/proto"
	"zeno/src/handler"
	"zeno/src/logger"
	"zeno/src/resp"

	"github.com/aidenfine/flog"
)

type NodeServer struct {
	pb.UnimplementedNodeServiceServer
	pb.UnimplementedElectionServiceServer
	NodeState         *NodeState // NodeState struct
	Nodes             []string
	electionDeadline  time.Time // time til election will be timed out
	ElectionTimeout   time.Duration
	electionRequested bool
}

func (s *NodeServer) Heartbeat(ctx context.Context, req *pb.NodeHeartbeatRequest) (*pb.NodeHeartbeatResponse, error) {
	s.NodeState.renewHeartbeat()
	logger.Log.Info("received heartbeat", flog.String("ping", req.Ping))
	return &pb.NodeHeartbeatResponse{
		Response: "OK",
	}, nil
}

// TODO: update the nodes state based on the election vote
// handle all other syncing
func (s *NodeServer) ElectionRequest(ctx context.Context, req *pb.RequestVote) (*pb.RequestVoteResponse, error) {
	if req.Term < s.NodeState.currentTerm {
		s.NodeState.currentTerm = req.Term
	}
	return &pb.RequestVoteResponse{
		VoteGranted: true,
		Term:        s.NodeState.currentTerm,
	}, nil
}

func (s *NodeServer) ForwardCommand(ctx context.Context, req *pb.ForwardCommandRequestV2) (*pb.ForwardCommandResponseV2, error) {
	logger.Log.Info("received command", flog.String("type", req.Command), flog.Array("command", req.Args), "node state term", s.NodeState.currentTerm)
	handlerFunc, ok := handler.Handlers[req.Command]
	if !ok {
		return &pb.ForwardCommandResponseV2{
				Term:          s.NodeState.currentTerm,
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

	res := handlerFunc(args)
	result := res.Bulk
	if result == "" {
		result = res.Str
	}
	// at this point we assume nothing went wrong?
	return &pb.ForwardCommandResponseV2{
		Term:          s.NodeState.currentTerm,
		Sucess:        true,
		ConflictIndex: 0,
		ConflictTerm:  0,
	}, nil
}

func (s *NodeServer) HasLeaderSentHeartbeat() bool {
	return s.NodeState.heartbeatValidAt(time.Now())
}

// messages to all nodes must be sent at the exact same time.
func (s *NodeServer) ShouldRequestElection() (*pb.RequestVote, bool) {
	now := time.Now()
	if s.electionRequested && now.Before(s.electionDeadline) {
		logger.Log.Info("election has been requested already still waiting", "deadline", s.electionDeadline, "current time", time.Now())
		return &pb.RequestVote{}, false
	}

	if !s.electionRequested {
		deadline := now.Add(s.ElectionTimeout)
		s.electionDeadline = deadline
		s.electionRequested = true
		s.NodeState.currentTerm++ // increment node term
	}

	logger.Log.Info("node state after requesting vote", "deadline", s.electionDeadline, "electionRequested", s.electionRequested, "node state current term", s.NodeState.currentTerm)

	return &pb.RequestVote{
		Term:         s.NodeState.currentTerm,
		NodeId:       2,
		LastLogIndex: 0,
		LastLogTerm:  s.NodeState.currentTerm - 1,
	}, true
}
