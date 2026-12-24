# Zeno

Zeno is an in-memory key-value store. Clients connect directly to the configured
leader on port 6379. The leader executes reads and writes locally and sends
successful writes asynchronously to writable followers over gRPC.

## Local Docker cluster

With Docker and Compose v2.23.1 or newer:

```sh
make docker-up N=3
redis-cli -h 127.0.0.1 -p 6379 SET greeting hello
redis-cli -h 127.0.0.1 -p 6379 GET greeting
make docker-down
```

N counts all nodes, including the leader (node-1). The default is three.
N=1 runs a standalone leader. Re-run docker-up with a different count to resize.
Removing or recreating containers discards their in-memory data, including when
the leader is recreated to apply a changed cluster configuration.

## Run from source

With Go 1.26.10, run `make build`. Start the following commands in separate
terminals from the repository root:

```sh
./bin/zeno-node --name node-b --listen 127.0.0.1:6381
./bin/zeno-node --name node-a --config examples/local.yaml
```

Passing --config starts the leader's RESP listener. The leader excludes its
own cluster.leader entry when connecting to followers. Each follower listens
for replication on its --listen address.

## Deploy

Build the shared image with `docker build -t zeno-node .`. On each follower
machine, run `docker run -d -p 6380:6380 zeno-node`. Set cluster.leader and
cluster.nodes in zeno.yaml to the addresses of your deployment. On the designated
leader machine, start the client endpoint:

```sh
docker run -d -p 6379:6379 -v "$PWD/zeno.yaml:/app/zeno.yaml:ro" \
  zeno-node --config /app/zeno.yaml
```

Leader selection is static. If the leader stops, client requests stop until a
leader is available at the client endpoint.
