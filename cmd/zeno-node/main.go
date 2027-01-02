package main

import (
	"context"
	"flag"
	"os"
	"os/signal"
	"syscall"
	"zeno/src/config"
	"zeno/src/logger"
	"zeno/src/node"
)

func main() {
	hostname, _ := os.Hostname()
	path := flag.String("config", "", "cluster configuration")
	peer := flag.String("peer-config", "", "alias for --config")
	listen := flag.String("listen", ":6380", "internal node RPC listen address")
	name := flag.String("name", hostname, "configured node name (defaults to hostname)")
	logLevel := flag.String("log-level", "INFO", "sets log level for internal logger")
	flag.Parse()
	logger.Init(*name, *logLevel)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	if *path == "" {
		*path = *peer
	}
	cfg := config.Default()
	var err error
	if *path != "" {
		cfg, err = config.Load(*path)
	}
	if err == nil {
		err = node.Run(ctx, cfg, *name, *listen)
	}
	stop()
	if err != nil {
		logger.Log.Error("node failed", "error", err.Error())
	}
	err = logger.Log.Close()
	if err != nil {
		os.Exit(1)
	}
}
