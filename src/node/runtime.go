package node

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"sync"
	"time"

	"google.golang.org/grpc"
	pb "zeno/proto"
	"zeno/src/config"
	"zeno/src/gateway"
	"zeno/src/logger"
	"zeno/src/replication"
	"zeno/src/utils"
)

// Run serves peer RPCs for the process lifetime. Configured members also participate in elections.
func Run(parent context.Context, cfg *config.Config, name, listen string) error {
	interval := cfg.Heartbeat.Interval.Duration
	state := NewNodeState(interval)
	ns := &NodeServer{NodeState: state, ElectionTimeout: interval}
	var cluster *replication.Cluster
	if len(cfg.Cluster.Nodes) > 0 {
		var self string
		for _, n := range cfg.Cluster.Nodes {
			if n.Name == name || n.IP == name || n.IP == listen {
				if self != "" {
					return fmt.Errorf("ambiguous cluster membership for %q at %s", name, listen)
				}
				self = n.IP
			}
		}
		if self == "" {
			return fmt.Errorf("no member matches %q at %s; set --name to this member's configured name", name, listen)
		}
		var err error
		cluster, err = replication.New(cfg.Cluster, cfg.RPC, self)
		if err != nil {
			return err
		}
		defer cluster.Close()
	}
	l, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	server := grpc.NewServer()
	pb.RegisterNodeServiceServer(server, ns)
	pb.RegisterElectionServiceServer(server, ns)
	ctx, cancel := context.WithCancel(parent)
	var workers sync.WaitGroup
	defer func() { cancel(); server.Stop(); workers.Wait() }()
	rpcDone := make(chan error, 1)
	workers.Go(func() { rpcDone <- server.Serve(l) })
	if cluster == nil {
		select {
		case <-ctx.Done():
			return nil
		case err := <-rpcDone:
			return err
		}
	}
	ticker := time.NewTicker(max(time.Millisecond, interval/8))
	defer ticker.Stop()
	queue := utils.NewQueue[utils.Message]()
	for {
		state.electionMu.Lock()
		role, term, changed := state.role, state.currentTerm, state.changed
		state.electionMu.Unlock()
		if role == leader {
			leaderCtx, stop := context.WithCancel(ctx)
			done := make(chan error, 1)
			workers.Go(func() { done <- serveLeader(leaderCtx, cfg, cluster, queue, term) })
			select {
			case <-changed:
				stop()
				if err := <-done; err != nil {
					return err
				}
			case err := <-done:
				stop()
				return err
			case err := <-rpcDone:
				stop()
				return err
			case <-ctx.Done():
				stop()
				return nil
			}
			continue
		}
		select {
		case <-changed:
		case <-ticker.C:
			if req, ok := ns.ShouldRequestElection(); ok {
				results, _ := cluster.SendRequestVote(req)
				ns.ProcessElection(req.Term, results)
			}
		case <-ctx.Done():
			return nil
		case err := <-rpcDone:
			return err
		}
	}
}

func serveLeader(parent context.Context, cfg *config.Config, c *replication.Cluster, queue *utils.Queue[utils.Message], term uint64) error {
	l, err := net.Listen("tcp", net.JoinHostPort("", strconv.Itoa(cfg.Server.RESPPort)))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(parent)
	var workers sync.WaitGroup
	defer func() { cancel(); workers.Wait() }()
	workers.Go(func() {
		ticker := time.NewTicker(cfg.Heartbeat.Interval.Duration)
		defer ticker.Stop()
		for ctx.Err() == nil {
			failed, _ := c.SendHeartbeat()
			for _, addr := range c.ReconcileHealth(failed) {
				if err := c.RestartNode(addr, queue); err != nil {
					logger.Log.Error("node recovery failed", "node", addr, "error", err)
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	})
	logger.Log.Info("elected leader", "term", term, "address", l.Addr().String())
	return gateway.Serve(ctx, l, c, queue)
}
