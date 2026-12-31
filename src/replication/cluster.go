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

// // ReconcileHealth diffs this round's heartbeat failures against the last
// // known state and returns the nodes that just recovered (were down, now
// // responding). Newly failed nodes are recorded as down. This is what turns a
// // stateless per-round heartbeat into up/down *transition* detection.
// func (n *Cluster) ReconcileHealth(failedNodes []string) (recovered []string) {
// 	n.mu.Lock()
// 	defer n.mu.Unlock()

// 	failedSet := make(map[string]bool, len(failedNodes))
// 	for _, ip := range failedNodes {
// 		failedSet[ip] = true
// 		if n.nodeState[ip] != DownState {
// 			logger.Log.Info("node went down", flog.String("severity", "WARN"), flog.String("node", ip))
// 			n.nodeState[ip] = DownState
// 		}
// 	}

// 	for ip := range n.nodeState {
// 		if n.nodeState[ip] == DownState && !failedSet[ip] && n.desiredState[ip] != DownState {
// 			logger.Log.Info("node recovered", flog.String("node", ip))
// 			recovered = append(recovered, ip)
// 		}
// 	}
// 	return recovered
// }

// // RestartNodes takes a list of node ips (strings) and will wait for these nodes to come back to life.
// // If node B goes down RestartNode is responsible for making sure node B is up to date when node B comes
// // back up
// func (n *Cluster) RestartNode(node string, queuedMessages *utils.Queue[utils.Message]) error {
// 	// make sure node is in readonly
// 	n.mu.Lock()
// 	state := n.nodeState[node]
// 	n.mu.Unlock()
// 	if state != ReadAndWriteState {
// 		// send command to update node state to other
// 		logger.Log.Info("node not in correct state", flog.Int("nodeState", state))
// 	}

// 	logger.Log.Info("Starting restart node process", flog.Int("queue_len", queuedMessages.QueueLength()))
// 	for !queuedMessages.IsEmpty() {
// 		item, _ := queuedMessages.Dequeue()
// 		nodePeer, err := n.peer(node)
// 		if err != nil {
// 			if err.Error() == "peer unavailable" {
// 				logger.Log.Info("peer returned nil", "peer", nodePeer, "node", node)
// 			}
// 			return err

// 		}

// 		res, err := nodePeer.forwardCommand(item.Command, item.Args)
// 		if err != nil {
// 			logger.Log.Error("failed to get response", flog.String("error", err.Error()))
// 			return err
// 		}
// 		logger.Log.Info("res from forwardcommand RestartNode()", flog.Any("res", res))
// 	}

// 	// TODO: we still need to sync from the main items, how do we ensure that the node stays up to date now.
// 	// example if node cannot be written to by the main args, since its being sync'd do we need to queue the live feed again?
// 	return nil

// }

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
