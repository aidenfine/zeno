package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"zeno/src/handler"
)

func TestMain(m *testing.M) {
	if os.Getenv("ZENO_E2E_CHILD") == "1" {
		go func() {
			out := json.NewEncoder(os.NewFile(3, "snapshots"))
			for {
				var request [1]byte
				if _, err := io.ReadFull(os.Stdin, request[:]); err != nil {
					return
				}
				handler.SETsMu.RLock()
				handler.HSETsMu.RLock()
				err := out.Encode(storeSnapshot{handler.SETs, handler.HSETs})
				handler.HSETsMu.RUnlock()
				handler.SETsMu.RUnlock()
				if err != nil {
					return
				}
			}
		}()
		main()
		return
	}
	os.Exit(m.Run())
}

type member struct {
	rpc, resp string
	cmd       *exec.Cmd
	request   io.WriteCloser
	reply     *os.File
	decoder   *json.Decoder
}

func (n *member) start(t *testing.T, config string) {
	t.Helper()
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	n.cmd = exec.Command(path, "--name", n.rpc, "--listen", n.rpc, "--config", config)
	n.cmd.Env = append(os.Environ(), "ZENO_E2E_CHILD=1")
	log, err := os.CreateTemp(t.TempDir(), "node-*.log")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		log.Close()
		if t.Failed() {
			data, _ := os.ReadFile(log.Name())
			t.Logf("%s: %s", n.rpc, data)
		}
	})
	n.cmd.Stdout, n.cmd.Stderr = log, log
	n.request, err = n.cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	t.Cleanup(func() { reader.Close(); n.request.Close() })
	n.reply, n.decoder = reader, json.NewDecoder(reader)
	n.cmd.ExtraFiles = []*os.File{writer}
	if err := n.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if n.cmd.ProcessState == nil {
			n.kill(t)
		}
	})
}

func (n *member) kill(t *testing.T) {
	t.Helper()
	if err := n.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	var exit *exec.ExitError
	if err := n.cmd.Wait(); !errors.As(err, &exit) {
		t.Fatalf("waiting for killed node %s: %v", n.rpc, err)
	}
}

func (n *member) command(want string, args ...string) error {
	conn, err := net.DialTimeout("tcp", n.resp, 200*time.Millisecond)
	if err != nil {
		return err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(time.Second))
	var frame strings.Builder
	fmt.Fprintf(&frame, "*%d\r\n", len(args))
	for _, arg := range args {
		fmt.Fprintf(&frame, "$%d\r\n%s\r\n", len(arg), arg)
	}
	if _, err := io.WriteString(conn, frame.String()); err != nil {
		return err
	}
	buf := make([]byte, len(want))
	_, err = io.ReadFull(conn, buf)
	if string(buf) != want {
		return fmt.Errorf("%s %v: got %q, want %q (%v)", n.resp, args, buf, want, err)
	}
	return err
}

func waitLeader(t *testing.T, nodes []*member) *member {
	t.Helper()
	for deadline := time.Now().Add(12 * time.Second); time.Now().Before(deadline); {
		var leaders []*member
		for _, n := range nodes {
			if n.command("+PONG\r\n", "PING") == nil {
				leaders = append(leaders, n)
			}
		}
		if len(leaders) == 1 {
			return leaders[0]
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("timed out waiting for one RESP leader")
	return nil
}

type storeSnapshot struct {
	Strings map[string]string
	Hashes  map[string]map[string]string
}

func checkStores(t *testing.T, nodes []*member, want storeSnapshot) {
	t.Helper()
	for _, n := range nodes {
		deadline := time.Now().Add(5 * time.Second)
		for {
			if err := n.reply.SetReadDeadline(deadline); err != nil {
				t.Fatal(err)
			}
			if _, err := n.request.Write([]byte{1}); err != nil {
				t.Fatal(err)
			}
			var got storeSnapshot
			if err := n.decoder.Decode(&got); err != nil {
				t.Fatalf("%s snapshot: %v", n.rpc, err)
			}
			if reflect.DeepEqual(got, want) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s store: got %v, want %v", n.rpc, got, want)
			}
			time.Sleep(25 * time.Millisecond)
		}
	}
}

func startCluster(t *testing.T) []*member {
	t.Helper()
	if testing.Short() {
		t.Skip("starts three node processes")
	}
	var reservations []net.Listener
	address := func() string {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		reservations = append(reservations, l)
		t.Cleanup(func() { l.Close() })
		return l.Addr().String()
	}
	var nodes []*member
	cluster := "cluster:\n  nodes:\n"
	for range 3 {
		n := &member{rpc: address(), resp: address()}
		nodes = append(nodes, n)
		cluster += fmt.Sprintf("    - ip: %s\n", n.rpc)
	}
	for _, l := range reservations {
		l.Close()
	}
	for _, n := range nodes {
		_, port, _ := net.SplitHostPort(n.resp)
		path := filepath.Join(t.TempDir(), "cluster.yaml")
		config := cluster + "heartbeat:\n  interval: 500ms\nserver:\n  resp_port: " + port + "\n"
		if err := os.WriteFile(path, []byte(config), 0600); err != nil {
			t.Fatal(err)
		}
		n.start(t, path)
	}
	return nodes
}

func TestClusterCommands(t *testing.T) {
	leader := waitLeader(t, startCluster(t))
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"PING"}, "+PONG\r\n"},
		{[]string{"SET", "name", "joe"}, "+OK\r\n"},
		{[]string{"GET", "name"}, "$3\r\nJoe\r\n"},
		{[]string{"HSET", "users", "42", "Lin"}, "+OK\r\n"},
		{[]string{"HGET", "users", "42"}, "$3\r\nLin\r\n"},
		{[]string{"HGETALL", "users"}, "*2\r\n$2\r\n42\r\n$3\r\nLin\r\n"},
	} {
		if err := leader.command(tc.want, tc.args...); err != nil {
			t.Fatal(err)
		}
	}
}

func TestClusterFollowerReplication(t *testing.T) {
	nodes := startCluster(t)
	leader := waitLeader(t, nodes)
	want := storeSnapshot{map[string]string{"name": "Joe"}, map[string]map[string]string{"users": {"42": "Lin"}}}
	for _, args := range [][]string{{"SET", "name", "Joe"}, {"HSET", "users", "42", "Lin"}} {
		if err := leader.command("+OK\r\n", args...); err != nil {
			t.Fatal(err)
		}
	}
	checkStores(t, nodes, want)
	if err := leader.command("+OK\r\n", "SET", "name", "Lin"); err != nil {
		t.Fatal(err)
	}
	want.Strings["name"] = "Lin"
	checkStores(t, nodes, want)
}

func TestClusterFailover(t *testing.T) {
	nodes := startCluster(t)
	leader := waitLeader(t, nodes)
	if err := leader.command("+OK\r\n", "SET", "before", "one"); err != nil {
		t.Fatal(err)
	}
	want := storeSnapshot{map[string]string{"before": "one"}, map[string]map[string]string{}}
	checkStores(t, nodes, want)
	leader.kill(t)
	survivors := slices.DeleteFunc(nodes, func(n *member) bool { return n == leader })
	next := waitLeader(t, survivors)
	if err := next.command("$3\r\none\r\n", "GET", "before"); err != nil {
		t.Fatal(err)
	}
	if err := next.command("+OK\r\n", "SET", "after", "two"); err != nil {
		t.Fatal(err)
	}
	want.Strings["after"] = "two"
	checkStores(t, survivors, want)
}
