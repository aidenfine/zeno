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
	NodeState                 *NodeState    // NodeState struct
	ExpectedHeartbeatInterval time.Duration // ExpectedHeartbeatInterval gives the expected heartbeat interval
}

// TODO: fix race condition here. (low prio most likely wont happen)
func (s *NodeServer) Heartbeat(ctx context.Context, req *pb.NodeHeartbeatRequest) (*pb.NodeHeartbeatResponse, error) {
	s.NodeState.lastHeartbeat = time.Now().Unix()
	logger.Log.Info("received heartbeat", flog.String("ping", req.Ping), "time", s.NodeState.lastHeartbeat)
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
	lastHeartbeat := time.Unix(s.NodeState.lastHeartbeat, 0)
	deadline := lastHeartbeat.Add(s.ExpectedHeartbeatInterval + 250*time.Millisecond) // 250 ms grace period
	logger.Log.Info("HasLeaderSentHeartbeat", "deadline", deadline, "lastHeartbeat", lastHeartbeat)
	return time.Now().Before(deadline)
}

func (s *NodeServer) RequestVote() error {
	logger.Log.Info("Node Requesting vote")
	return nil
}
