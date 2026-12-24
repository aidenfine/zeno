.PHONY: proto build run run-node clean bench loadtest

proto:
	protoc --go_out=. --go_opt=module=zeno --go-grpc_out=. --go-grpc_opt=module=zeno proto/*.proto

build:
	go build -o bin/zeno-node ./cmd/zeno-node

run: build
	./bin/zeno-node --config zeno.yaml $(ARGS)

run-node: build
	./bin/zeno-node $(ARGS)

bench:
	go test -run '^$$' -bench . -benchmem ./...

loadtest:
	go run ./bench $(ARGS)

clean:
	go clean
	rm -f bin/zeno-controlplane bin/zeno-node

N ?= 3
export N

.PHONY: docker-up docker-down
docker-up:
	sh scripts/local-cluster.sh "$$N" up --build -d --remove-orphans

docker-down:
	sh scripts/local-cluster.sh 1 down --remove-orphans
