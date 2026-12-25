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

func (s *NodeServer) Heartbeat(ctx context.Context, req *pb.NodeHeartbeatRequest) (*pb.NodeHeartbeatResponse, error) {
	s.NodeState.lastHeartbeat = time.Now().Unix()
	logger.Log.Info("received heartbeat", flog.String("ping", req.Ping), "time", s.NodeState.lastHeartbeat)
	return &pb.NodeHeartbeatResponse{
		Response: "OK",
	}, nil

}

func (s *NodeServer) ForwardCommand(ctx context.Context, req *pb.ForwardCommandRequest) (*pb.ForwardCommandResponse, error) {
	logger.Log.Info("received command", flog.String("type", req.Command), flog.Array("command", req.Args))
	handlerFunc, ok := handler.Handlers[req.Command]
	if !ok {
		return &pb.ForwardCommandResponse{Success: false, Error: "invalid command"}, nil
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
	return &pb.ForwardCommandResponse{Success: true, Result: result, Type: res.Type}, nil
}

func (s *NodeServer) HasLeaderSentHeartbeat() bool {
	lastHeartbeat := time.Unix(s.NodeState.lastHeartbeat, 0)
	deadline := lastHeartbeat.Add(s.ExpectedHeartbeatInterval + 250*time.Millisecond) // 250 ms grace period
	logger.Log.Info("HasLeaderSentHeartbeat", "deadline", deadline, "lastHeartbeat", lastHeartbeat)
	return time.Now().Before(deadline)
}
