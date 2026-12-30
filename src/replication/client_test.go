package replication

import (
	"context"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	pb "zeno/proto"
	"zeno/src/config"
	"zeno/src/resp"

	"google.golang.org/grpc"
)

type pingServer struct {
	pb.UnimplementedNodeServiceServer
}

func (pingServer) ForwardCommand(_ context.Context, req *pb.ForwardCommandRequestV2) (*pb.ForwardCommandResponseV2, error) {
	return &pb.ForwardCommandResponseV2{Sucess: req.Command == "PING"}, nil
}

func (pingServer) Heartbeat(_ context.Context, req *pb.NodeHeartbeatRequest) (*pb.NodeHeartbeatResponse, error) {
	if req.Ping == "PING" {
		return &pb.NodeHeartbeatResponse{Response: "OK"}, nil
	}
	return &pb.NodeHeartbeatResponse{}, nil
}

type countingListener struct {
	net.Listener
	accepted atomic.Int64
}

func (l *countingListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err == nil {
		l.accepted.Add(1)
	}
	return conn, err
}

// TODO: fix race condition
func TestConcurrentCommandsAndHeartbeatsReuseConnection(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	counted := &countingListener{Listener: listener}
	server := grpc.NewServer()
	pb.RegisterNodeServiceServer(server, pingServer{})
	go server.Serve(counted)
	defer server.Stop()
	cfg := config.Default()
	addr := listener.Addr().String()
	cluster, err := New(config.ClusterConfig{Leader: "leader", Nodes: []config.NodeConfig{{IP: addr, State: "read-write"}}}, cfg.RPC, "leader")
	if err != nil {
		t.Fatal(err)
	}
	defer cluster.Close()
	var wg sync.WaitGroup
	for i := range 100 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			nodePeer, err := cluster.peer(addr)
			if err != nil {
				t.Errorf("Failed:%v", err)
			}
			if i%2 == 0 {
				result, err := nodePeer.forwardCommand("PING", []resp.Value{})
				if err != nil || result.Sucess != true {
					t.Errorf("PING: %v, %v", result, err)
				}
			} else {
				result, err := nodePeer.heartbeat()
				if err != nil || result.Response != "OK" {
					t.Errorf("heartbeat: %v, %v", result, err)
				}
			}
		}()
	}
	wg.Wait()
	if got := counted.accepted.Load(); got != 1 {
		t.Fatalf("opened %d TCP connections for concurrent RPCs; want 1", got)
	}
	nodePeer, err := cluster.peer(addr)
	if err != nil {
		t.Errorf("Failed:%v", err)
	}
	if nodePeer.timeout != 2*time.Second {
		t.Fatal("configured timeout lost")
	}
}
