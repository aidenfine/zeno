#!/bin/sh
set -eu

case "$1" in
    ''|0*|*[!0-9]*) echo "N must be a positive integer (for example, N=3)" >&2; exit 2 ;;
esac
count=$1
shift

# Each service gets a stable DNS name on the Compose network.
awk -v count="$count" 'BEGIN {
    print "services:"
    for (i = 1; i <= count; i++) {
        print "  node-" i ":"
        print "    image: zeno-local-node"
        if (i == 1) print "    build: {context: ., target: node}"
        else print "    pull_policy: never"
        print "    hostname: node-" i
        if (i == 1) {
            print "    command: [--config, /app/zeno.yaml]"
            print "    ports: [\"127.0.0.1:6379:6379\"]"
        } else print "    command: [--peer-config, /app/zeno.yaml]"
        print "    configs:"
        print "      - source: cluster"
        print "        target: /app/zeno.yaml"
    }
    print "configs:"
    print "  cluster:"
    print "    content: |"
    print "      cluster:"
    print "        leader: node-1"
    print "        nodes:"
    for (i = 1; i <= count; i++) {
        print "          - ip: node-" i
        print "            name: node-" i
        print "            state: read-write"
    }
}' | docker compose -p zeno-local -f - "$@"
