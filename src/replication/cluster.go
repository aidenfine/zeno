package replication

import (
	"errors"
	"fmt"
	"sync"
	"time"
	pb "zeno/proto"
	"zeno/src/config"
	"zeno/src/handler"
	"zeno/src/logger"
	"zeno/src/resp"

	"github.com/aidenfine/flog"
)

type Cluster struct {
	peers            map[string]*peerClient
	unreachableSince map[string]time.Time // map using same key as peers mapping time since a node has been unreachable
	mu               sync.Mutex
}

type VoteResult struct {
	Response *pb.RequestVoteResponse
	Err      error
}

func New(cfg config.ClusterConfig, rpc config.RPCConfig, self string) (*Cluster, error) {
	n := &Cluster{
		peers:            make(map[string]*peerClient),
		unreachableSince: make(map[string]time.Time),
	}
	for _, node := range cfg.Nodes {
		if node.IP == self {
			continue
		}
		peer, err := newPeerClient(node.IP, rpc.DialPort, rpc.Timeout.Duration)
		if err != nil {
			n.Close()
			return nil, fmt.Errorf("create peer %s: %w", node.IP, err)
		}
		n.peers[node.IP] = peer
	}
	return n, nil
}

func (n *Cluster) peer(addr string) (*peerClient, error) {
	p := n.peers[addr]
	if p == nil {
		return nil, errors.New("peer unavaliable")
	}
	return p, nil
}

// Close releases the long-lived gRPC channels. Call after stopping request handling.
func (n *Cluster) Close() error {
	var errs []error
	for _, peer := range n.peers {
		errs = append(errs, peer.conn.Close())
	}
	return errors.Join(errs...)
}

func (n *Cluster) SendHeartbeat() ([]string, error) {

	var (
		mu          sync.Mutex
		wg          sync.WaitGroup
		failedNodes = []string{}
	)
	for node := range n.peers {
		wg.Add(1)
		go func(node string) {
			defer wg.Done()
			nodePeer, err := n.peer(node)
			if err != nil {
				if err.Error() == "peer unavailable" {
					logger.Log.Info("peer returned nil", "peer", nodePeer, "node", node)
				}
				return // exit node is down or doesnt exist anymore
			}
			resp, err := nodePeer.heartbeat()
			logger.Log.Info("heartbeat resp", flog.Any("resp", resp))
			failed := err != nil || resp.GetResponse() != "OK"
			n.checkIfNodeConnectionIsUpToDate(node, failed)
			if failed {
				mu.Lock()
				failedNodes = append(failedNodes, node)
				mu.Unlock()
			}
		}(node)
	}
	wg.Wait()
	return failedNodes, nil
}

// SendCommand executes client requests against the leader's local store.
func (n *Cluster) SendCommand(command string, args []resp.Value) resp.Value {
	apply, ok := handler.Handlers[command]
	if !ok {
		return resp.Value{Type: "error", Str: "ERR invalid command"}
	}
	result := apply(args)
	if result.Type == "error" || (command != "SET" && command != "HSET") {
		return result
	}
	for node := range n.peers {
		go func(node string) {
			nodePeer, err := n.peer(node)
			if err != nil {
				if err.Error() == "peer unavailable" {
					logger.Log.Info("peer returned nil", "peer", nodePeer, "node", node)
				}
				return // exit node is down or doesnt exist anymore
			}
			if _, err := nodePeer.forwardCommand(command, args); err != nil {
				logger.Log.Error("replication failed", flog.String("node", node), flog.String("error", err.Error()))
			}
		}(node)
	}

	return result
}

func (n *Cluster) SendRequestVote(request *pb.RequestVote) (map[string]VoteResult, error) {
	var (
		mu      sync.Mutex
		wg      sync.WaitGroup
		results = make(map[string]VoteResult)
	)
	for node := range n.peers {
		wg.Add(1)
		go func(node string) {
			defer wg.Done()
			nodePeer, err := n.peer(node)
			logger.Log.Info("nodePeer state", "node", node, "nodePeer", nodePeer)
			if err != nil {
				if err.Error() == "peer unavailable" {
					logger.Log.Info("peer returned nil", "peer", nodePeer, "node", node)
				}
				return // exit node is down or doesnt exist anymore
			}
			resp, err := nodePeer.requestElection(request)
			logger.Log.Info("request election response", "resp", resp)
			mu.Lock()
			results[node] = VoteResult{Response: resp, Err: err}
			mu.Unlock()
		}(node)
	}

	wg.Wait()
	return results, nil
}

func (n *Cluster) checkIfNodeConnectionIsUpToDate(node string, failed bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	logger.Log.Info("checking node connection", "unreachableNodes", n.unreachableSince)
	if !failed {
		delete(n.unreachableSince, node)
		return
	}
	if _, exists := n.unreachableSince[node]; !exists {
		n.unreachableSince[node] = time.Now()
	}
}
