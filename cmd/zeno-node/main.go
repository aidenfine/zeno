package main

import (
	"context"
	"flag"
	"net"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
	pb "zeno/proto"
	"zeno/src/config"
	"zeno/src/gateway"
	"zeno/src/logger"
	"zeno/src/node"
	"zeno/src/replication"
	"zeno/src/utils"

	"github.com/aidenfine/flog"
	"google.golang.org/grpc"
)

func main() {
	hostname, err := os.Hostname()
	if err != nil || hostname == "" {
		hostname = "zeno-node"
	}

	configPath := flag.String("config", "", "serve client requests as leader with this cluster configuration")
	peerConfig := flag.String("peer-config", "", "cluster configuration for a storage node")
	listen := flag.String("listen", ":6380", "internal node RPC listen address")
	name := flag.String("name", hostname, "node name used as the log service name (defaults to hostname)")

	flag.Parse()
	logger.Init(*name)
	defer logger.Log.Close()

	path := *configPath
	if path == "" {
		path = *peerConfig
	}

	interval := config.Default().Heartbeat.Interval.Duration
	var nodes []string
	var cluster *replication.Cluster
	if path != "" {
		cfg, err := config.Load(path)
		if err != nil {
			logger.Log.Error("failed to load config", flog.String("error", err.Error()))
			os.Exit(1)
		}
		cluster, err = replication.New(cfg.Cluster, cfg.RPC)
		if err != nil {
			logger.Log.Error("failed to create cluster", flog.String("error", err.Error()))
			os.Exit(1)
		}
		defer cluster.Close()
		if *configPath != "" {
			if err := runLeader(cfg, cluster); err != nil {
				logger.Log.Error("leader failed", flog.String("error", err.Error()))
				os.Exit(1)
			}
			return
		}
		interval = cfg.Heartbeat.Interval.Duration
		for _, n := range cfg.Cluster.Nodes {
			nodes = append(nodes, n.IP)
		}
	}
	l, err := net.Listen("tcp", *listen)
	if err != nil {
		logger.Log.Error("node listen failed", flog.String("error", err.Error()))
		os.Exit(1)
	}

	nodeServer := &node.NodeServer{NodeState: node.NewNodeState(interval), Nodes: nodes, ElectionTimeout: (time.Second * 2)}
	server := grpc.NewServer()

	// TODO: seperating client and election server is kinda ugly we should fix this later.
	pb.RegisterNodeServiceServer(server, nodeServer)
	pb.RegisterElectionServiceServer(server, nodeServer)

	// run to check if if leader has sent heartbeat
	termCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go utils.RunEveryNTime(termCtx, interval, func() {
		leaderUp := nodeServer.HasLeaderSentHeartbeat()
		logger.Log.Info("leader up response", "leaderUp", leaderUp)
		// only request vote once? so we dont loop voiting process?
		if !leaderUp {
			request, err := nodeServer.RequestVote()
			if err != nil {
				logger.Log.Error("failed to request vote", "err", err)
			}
			cluster.SendRequestVote(request)

		}

	})

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() { <-ctx.Done(); server.Stop() }()
	logger.Log.Info("storage node listening", flog.String("address", l.Addr().String()))
	if err := server.Serve(l); err != nil {
		logger.Log.Error("node failed", flog.String("error", err.Error()))
		os.Exit(1)
	}

}

// // we should rework this honestly, just vote for a leader at the start or something.
func runLeader(cfg *config.Config, cluster *replication.Cluster) error {
	l, err := net.Listen("tcp", net.JoinHostPort("", strconv.Itoa(cfg.Server.RESPPort)))
	if err != nil {
		return err
	}
	defer l.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	queue := utils.NewQueue[utils.Message]()
	go func() {
		ticker := time.NewTicker(cfg.Heartbeat.Interval.Duration)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				failed, err := cluster.SendHeartbeat()
				if err != nil {
					logger.Log.Error("heartbeat failed", flog.String("error", err.Error()))
					continue
				}
				for _, addr := range cluster.ReconcileHealth(failed) {
					if err := cluster.RestartNode(addr, queue); err != nil {
						logger.Log.Error("node recovery failed", flog.String("node", addr), flog.String("error", err.Error()))
					}
				}
			}
		}
	}()
	logger.Log.Info("leader listening", flog.String("address", l.Addr().String()))
	return gateway.Serve(ctx, l, cluster, queue)
}
