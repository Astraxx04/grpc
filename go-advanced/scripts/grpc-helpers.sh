# Source this from the repo root:  . ./scripts/grpc-helpers.sh
# Then:  inv list  /  inv describe inventory.InventoryService
#        inv inventory.InventoryService/GetProduct -d '{"id":"prod-001"}'
#        export TOKEN=$(make token); ord order.OrderService/GetOrder -d '{"id":"..."}'

# Split args into grpcurl flags (must precede the address) and trailing
# tokens (method, or "describe <symbol>", which must follow it).
_grpc_split() {
  _GFLAGS=(); _GREST=()
  while [ $# -gt 0 ]; do
    case "$1" in
      -d|-H|-rpc-header|-max-time|-connect-timeout|-keepalive-time|-authority|-servername|-protoset|-proto|-import-path)
        _GFLAGS+=("$1" "$2"); shift 2 ;;
      -*) _GFLAGS+=("$1"); shift ;;
      *)  _GREST+=("$1"); shift ;;
    esac
  done
}

# inventory-service: mTLS
inv() {
  _grpc_split "$@"
  grpcurl -cacert certs/ca.crt -cert certs/test-client.crt -key certs/test-client.key \
          -servername inventory-service "${_GFLAGS[@]}" localhost:50052 "${_GREST[@]}"
}

# order-service: plaintext + JWT
ord() {
  _grpc_split "$@"
  grpcurl -plaintext -H "authorization: Bearer $TOKEN" \
          "${_GFLAGS[@]}" localhost:50051 "${_GREST[@]}"
}
