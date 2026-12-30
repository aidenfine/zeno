package replication

import (
	"errors"
	"fmt"
	"sync"
	pb "zeno/proto"
	"zeno/src/config"
	"zeno/src/handler"
	"zeno/src/logger"
	"zeno/src/resp"
	"zeno/src/utils"

	"github.com/aidenfine/flog"
)

const (
	NoReadOrWriteState = 0
	ReadState          = 1
	WriteState         = 2
	ReadAndWriteState  = 3
	DownState          = 4
)

type Cluster struct {
	nodes         []string // list of node ips (excludes this node)
	ipToContainer map[string]string
	nodeState     map[string]int // ip: node state (0 - no read or write, 1 - read, 2 - write, 3 - read and write (normal state), 4 - node is down)
	desiredState  map[string]int
	peers         map[string]*peerClient
	mu            sync.Mutex
}

type VoteResult struct {
	Response *pb.RequestVoteResponse
	Err      error
}

func New(cfg config.ClusterConfig, rpc config.RPCConfig, self string) (*Cluster, error) {
	n := &Cluster{

		ipToContainer: make(map[string]string),
		nodeState:     make(map[string]int),
		desiredState:  make(map[string]int),
		peers:         make(map[string]*peerClient),
	}
	states := map[string]int{"none": NoReadOrWriteState, "read": ReadState, "write": WriteState, "read-write": ReadAndWriteState, "down": DownState}
	for _, node := range cfg.Nodes {
		state, ok := states[node.State]
		if !ok {
			n.Close()
			return nil, fmt.Errorf("invalid state %q for node %s", node.State, node.IP)
		}
		if node.IP == self {
			continue
		}
		peer, err := newPeerClient(node.IP, rpc.DialPort, rpc.Timeout.Duration)
		if err != nil {
			n.Close()
			return nil, fmt.Errorf("create peer %s: %w", node.IP, err)
		}
		n.peers[node.IP] = peer
		n.ipToContainer[node.IP] = node.Name
		n.nodeState[node.IP] = state
		n.desiredState[node.IP] = state
		n.nodes = append(n.nodes, node.IP)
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

// ReconcileHealth diffs this round's heartbeat failures against the last
// known state and returns the nodes that just recovered (were down, now
// responding). Newly failed nodes are recorded as down. This is what turns a
// stateless per-round heartbeat into up/down *transition* detection.
func (n *Cluster) ReconcileHealth(failedNodes []string) (recovered []string) {
	n.mu.Lock()
	defer n.mu.Unlock()

	failedSet := make(map[string]bool, len(failedNodes))
	for _, ip := range failedNodes {
		failedSet[ip] = true
		if n.nodeState[ip] != DownState {
			logger.Log.Info("node went down", flog.String("severity", "WARN"), flog.String("node", ip))
			n.nodeState[ip] = DownState
		}
	}

	for ip := range n.nodeState {
		if n.nodeState[ip] == DownState && !failedSet[ip] && n.desiredState[ip] != DownState {
			logger.Log.Info("node recovered", flog.String("node", ip))
			recovered = append(recovered, ip)
			n.nodeState[ip] = n.desiredState[ip]
		}
	}
	return recovered
}

// RestartNodes takes a list of node ips (strings) and will wait for these nodes to come back to life.
// If node B goes down RestartNode is responsible for making sure node B is up to date when node B comes
// back up
func (n *Cluster) RestartNode(node string, queuedMessages *utils.Queue[utils.Message]) error {
	// make sure node is in readonly
	n.mu.Lock()
	state := n.nodeState[node]
	n.mu.Unlock()
	if state != ReadAndWriteState {
		// send command to update node state to other
		logger.Log.Info("node not in correct state", flog.Int("nodeState", state))
	}

	logger.Log.Info("Starting restart node process", flog.Int("queue_len", queuedMessages.QueueLength()))
	for !queuedMessages.IsEmpty() {
		item, _ := queuedMessages.Dequeue()
		nodePeer, err := n.peer(node)
		if err != nil {
			if err.Error() == "peer unavailable" {
				logger.Log.Info("peer returned nil", "peer", nodePeer, "node", node)
			}
			return err

		}

		res, err := nodePeer.forwardCommand(item.Command, item.Args)
		if err != nil {
			logger.Log.Error("failed to get response", flog.String("error", err.Error()))
			return err
		}
		logger.Log.Info("res from forwardcommand RestartNode()", flog.Any("res", res))
	}

	// TODO: we still need to sync from the main items, how do we ensure that the node stays up to date now.
	// example if node cannot be written to by the main args, since its being sync'd do we need to queue the live feed again?
	return nil

}

func (n *Cluster) SendHeartbeat() ([]string, error) {

	var (
		mu          sync.Mutex
		wg          sync.WaitGroup
		failedNodes = []string{}
	)
	for _, node := range n.nodes {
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
			if err != nil || resp.Response != "OK" {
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
	for _, node := range n.nodes {
		n.mu.Lock()
		state := n.nodeState[node]
		n.mu.Unlock()

		if state != ReadAndWriteState && state != WriteState {
			logger.Log.Info("skipping replication due to state", flog.String("node", n.ipToContainer[node]), flog.Int("state", state))
			continue
		}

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
	for _, node := range n.nodes {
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
