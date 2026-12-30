package replication

import (
	"context"
	"net"
	"strconv"
	"time"
	pb "zeno/proto"
	"zeno/src/logger"
	"zeno/src/resp"

	"github.com/aidenfine/flog"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

// peerClient handles outbound gRPC calls to a single peer node.
// It knows *how* to talk to a peer, not *whether* we should — that
// policy lives in the cluster layer (see cluster.go).
// TODO: seperating client and election server is kinda ugly we should fix this later.
type peerClient struct {
	addr     string
	timeout  time.Duration
	conn     *grpc.ClientConn
	client   pb.NodeServiceClient
	election pb.ElectionServiceClient
}

func newPeerClient(addr string, port int, timeout time.Duration) (*peerClient, error) {
	if _, _, err := net.SplitHostPort(addr); err != nil {
		addr = net.JoinHostPort(addr, strconv.Itoa(port))
	}
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, err
	}
	return &peerClient{
		addr:     addr,
		timeout:  timeout,
		conn:     conn,
		client:   pb.NewNodeServiceClient(conn),
		election: pb.NewElectionServiceClient(conn),
	}, nil
}

func (p *peerClient) heartbeat() (*pb.NodeHeartbeatResponse, error) {
	ctx, cancel := context.WithTimeout(context.Background(), p.timeout)
	defer cancel()
	resp, err := p.client.Heartbeat(ctx, &pb.NodeHeartbeatRequest{
		Ping: "PING",
	})
	if err != nil {
		logger.Log.Error("failed to send heartbeat to node", flog.String("error", err.Error()))
		return nil, err
	}
	return resp, nil
}

func (p *peerClient) forwardCommand(command string, args []resp.Value) (*pb.ForwardCommandResponseV2, error) {
	strArgs := make([]string, len(args))
	for i, a := range args {
		strArgs[i] = a.Bulk
	}
	ctx, cancel := context.WithTimeout(context.Background(), p.timeout)
	defer cancel()
	resp, err := p.client.ForwardCommand(ctx, &pb.ForwardCommandRequestV2{
		Command: command,
		Args:    strArgs,
	})
	logger.Log.Info("response from forward command", "repsonse", resp)
	if err != nil {
		logger.Log.Error("failed to send message to node", flog.String("error", err.Error()))
		return nil, err
	}
	return resp, nil
}

func (p *peerClient) requestElection(request *pb.RequestVote) (*pb.RequestVoteResponse, error) {
	ctx, cancel := context.WithTimeout(context.Background(), p.timeout)
	defer cancel()

	resp, err := p.election.ElectionRequest(ctx, request)
	logger.Log.Info("send election request", "request", request, "response", resp)
	if err != nil {
		logger.Log.Error("failed to send election request")
		return nil, err
	}
	return resp, nil
}
