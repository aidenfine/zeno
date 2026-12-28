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
	NodeState *NodeState // NodeState struct
	Nodes     []string
}

func (s *NodeServer) Heartbeat(ctx context.Context, req *pb.NodeHeartbeatRequest) (*pb.NodeHeartbeatResponse, error) {
	s.NodeState.renewHeartbeat()
	logger.Log.Info("received heartbeat", flog.String("ping", req.Ping))
	return &pb.NodeHeartbeatResponse{
		Response: "OK",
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

func (s *NodeServer) RequestVote() error {
	logger.Log.Info("Node Requesting vote")
	return nil
}
