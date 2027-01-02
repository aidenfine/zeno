package gateway

import (
	"bufio"
	"context"
	"net"
	"testing"
	"time"

	"zeno/src/config"
	"zeno/src/replication"

	"zeno/src/utils"
)

func TestLeaderServesWithoutRPC(t *testing.T) {
	cfg := config.Default()
	addr := "leader"
	cluster, err := replication.New(config.ClusterConfig{Nodes: []config.NodeConfig{{IP: addr}}}, cfg.RPC, addr)
	if err != nil {
		t.Fatal(err)
	}
	defer cluster.Close()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	recorded := make(chan utils.Message, 3)
	go func() { done <- Serve(ctx, listener, cluster, func(m utils.Message) { recorded <- m }) }()
	conn, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	// Pipeline commands in one write to exercise reuse of the buffered RESP reader.
	_, err = conn.Write([]byte("*3\r\n$3\r\nSET\r\n$4\r\nname\r\n$4\r\nzeno\r\n*2\r\n$3\r\nGET\r\n$4\r\nname\r\n*1\r\n$7\r\nUNKNOWN\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(conn)
	for _, want := range []string{"+OK\r\n", "$4\r\n", "zeno\r\n", "-ERR invalid command\r\n"} {
		got, err := reader.ReadString('\n')
		if err != nil || got != want {
			t.Fatalf("response = %q, %v; want %q", got, err, want)
		}
	}
	if len(recorded) != 1 {
		t.Fatalf("recorded %d commands, want one successful write", len(recorded))
	}
	m := <-recorded
	if m.Command != "SET" || len(m.Args) != 2 || m.Args[0].Bulk != "name" || m.Args[1].Bulk != "zeno" {
		t.Fatalf("unexpected recorded message: %+v", m)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("gateway failed to stop")
	}
}
