# Zeno

Distributed key value store.

## Local Docker cluster

With Docker and Compose v2.23.1 or newer:

```sh
make docker-up N=3
redis-cli -h 127.0.0.1 -p 6379 SET greeting hello
redis-cli -h 127.0.0.1 -p 6379 GET greeting
make docker-down
```

## Run from source

With Go 1.26.10, run `make build`. Start the following commands in separate
terminals from the repository root:

```sh
./bin/zeno-node --name node-b --listen 127.0.0.1:6381
./bin/zeno-node --name node-a --config examples/local.yaml
```

## Deploy

Build the shared image with `docker build -t zeno-node .`. On each follower
machine, run `docker run -d -p 6380:6380 zeno-node`. Set cluster.nodes in zeno.yaml 
to the addresses of your deployment. On the designated leader machine, start the client endpoint:

```sh
docker run -d -p 6379:6379 -v "$PWD/zeno.yaml:/app/zeno.yaml:ro" \
  zeno-node --config /app/zeno.yaml
```
