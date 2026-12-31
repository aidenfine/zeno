package replication

import (
	"context"
	"google.golang.org/grpc"
	"testing"
	"time"
	pb "zeno/proto"
	"zeno/src/config"
)

func TestVoteRoundIncludesEveryRemotePeer(t *testing.T) {
	cfg := config.Default()
	self := "127.0.0.1:1"
	first := "127.0.0.1:2"
	second := "127.0.0.1:3"
	cfg.Cluster.Nodes = []config.NodeConfig{{IP: first}, {IP: self}, {IP: second}}
	c, err := New(cfg.Cluster, cfg.RPC, self)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	// Failed RPCs also produce a result for each peer contacted.
	results, err := c.SendRequestVote(&pb.RequestVote{})
	if err != nil {
		t.Fatal(err)
	}
	for _, addr := range []string{first, second} {
		if _, ok := results[addr]; !ok {
			t.Errorf("missing vote result for %s", addr)
		}
	}
	if _, ok := results[self]; ok {
		t.Error("sent vote request to self")
	}
}

type heartbeatStub struct {
	pb.NodeServiceClient
	response string
}

func (s *heartbeatStub) Heartbeat(context.Context, *pb.NodeHeartbeatRequest, ...grpc.CallOption) (*pb.NodeHeartbeatResponse, error) {
	return &pb.NodeHeartbeatResponse{Response: s.response}, nil
}

func TestHeartbeatTracksOutageUntilRecovery(t *testing.T) {
	stub := &heartbeatStub{response: "unhealthy"}
	c := &Cluster{
		peers:            map[string]*peerClient{"peer": {client: stub, timeout: time.Second}},
		unreachableSince: make(map[string]time.Time),
	}
	for range 2 {
		failed, err := c.SendHeartbeat()
		if err != nil || len(failed) != 1 || failed[0] != "peer" {
			t.Fatalf("failed heartbeat: peers=%v err=%v", failed, err)
		}
		if c.unreachableSince["peer"].IsZero() {
			t.Fatal("missing outage timestamp")
		}
		if stub.response == "unhealthy" {
			c.unreachableSince["peer"] = time.Unix(1, 0)
			stub.response = "still unhealthy"
		} else if !c.unreachableSince["peer"].Equal(time.Unix(1, 0)) {
			t.Fatal("repeated failure reset outage timestamp")
		}
	}
	stub.response = "OK"
	failed, err := c.SendHeartbeat()
	if err != nil || len(failed) != 0 || len(c.unreachableSince) != 0 {
		t.Fatalf("recovery: failed=%v unreachable=%v err=%v", failed, c.unreachableSince, err)
	}
}
