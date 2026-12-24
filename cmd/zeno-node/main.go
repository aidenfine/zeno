package main

import (
	"context"
	"flag"
	"net"
	"os"
	"os/signal"
	"syscall"
	pb "zeno/proto"
	"zeno/src/logger"
	"zeno/src/node"

	"github.com/aidenfine/flog"
	"google.golang.org/grpc"
)

func main() {
	configPath := flag.String("config", "", "serve client requests as leader with this cluster configuration")
	listen := flag.String("listen", ":6380", "internal node RPC listen address")
	hostname, err := os.Hostname()
	if err != nil || hostname == "" {
		hostname = "zeno-node"
	}
	name := flag.String("name", hostname, "node name used as the log service name (defaults to hostname)")
	flag.Parse()
	logger.Init(*name)
	defer logger.Log.Close()
	if *configPath != "" {
		if err := runLeader(*configPath); err != nil {
			logger.Log.Error("leader failed", flog.String("error", err.Error()))
			os.Exit(1)
		}
		return
	}
	l, err := net.Listen("tcp", *listen)
	if err != nil {
		logger.Log.Error("node listen failed", flog.String("error", err.Error()))
		os.Exit(1)
	}
	server := grpc.NewServer()
	pb.RegisterNodeServiceServer(server, &node.NodeServer{})
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() { <-ctx.Done(); server.Stop() }()
	logger.Log.Info("storage node listening", flog.String("address", l.Addr().String()))
	if err := server.Serve(l); err != nil {
		logger.Log.Error("node failed", flog.String("error", err.Error()))
		os.Exit(1)
	}
}
