# gRPC Advanced Patterns (Go)

Two gRPC services over Postgres, demonstrating mTLS, JWT auth, interceptors,
rich error details, idempotency, deadline propagation, compensating transactions,
and PostgreSQL LISTEN/NOTIFY streaming.

| Component         | Address          | Transport                        |
|-------------------|------------------|----------------------------------|
| order-service     | `localhost:50051`| plaintext + JWT (external edge)  |
| inventory-service | `localhost:50052`| mTLS (service-to-service)        |
| postgres          | `localhost:5432` | `grpc_advanced` db               |

`order-service` is the public edge: it validates JWTs from external clients, then
calls `inventory-service` over mTLS using its own client certificate.

## Prerequisites

- Docker + Docker Compose (services and database run in containers)
- Go 1.26+ (only to run the test client from the host)
- `openssl` (only to regenerate certificates)
- `protoc` + `protoc-gen-go` + `protoc-gen-go-grpc` (only to regenerate from `.proto`)

## Run it

```bash
make certs   # once — generates the dev CA, server certs, and client certs
make up      # builds images, starts postgres + both services
make client  # runs the 10-test client from the host
```

`make up` waits for the Postgres healthcheck before starting the services. The SQL
in `migrations/` runs automatically on first startup via the Postgres init hook, so
the schema and seed products are already there.

Other targets: `make logs`, `make ps`, `make psql`, `make down`, `make reset`
(`reset` also deletes the database volume, so migrations re-run on the next `up`).

## Certificates

`make certs` writes into `certs/`:

- `ca.{crt,key}` — dev CA that signs everything
- `inventory-server.{crt,key}` — SANs `localhost`, `inventory-service`, `127.0.0.1`
- `order-client.{crt,key}` — the identity `order-service` presents to `inventory-service`
- `test-client.{crt,key}` — the identity `cmd/client` presents to `inventory-service`
- `order-server.{crt,key}` — unused today; ready if `order-service` enables TLS

Certificates are mounted read-only into the containers, so regenerating them needs
only a `make down && make up`, not an image rebuild. They are dev-only: self-signed,
365-day, and the private keys are on disk unencrypted. Do not reuse them anywhere real.

## Configuration

Services read their config from the environment (`docker-compose.yml` sets them);
`.env` holds the values for the host-run client.

| Variable                | Default                        | Used by            |
|-------------------------|--------------------------------|--------------------|
| `DATABASE_URL`          | —                              | both services      |
| `CERT_DIR`              | `certs`                        | both, client       |
| `GRPC_PORT`             | `50051` / `50052`              | both services      |
| `INVENTORY_ADDR`        | `localhost:50052`              | order-service, client |
| `INVENTORY_SERVER_NAME` | `inventory-service`            | order-service, client |
| `ORDER_ADDR`            | `localhost:50051`              | client             |
| `JWT_SECRET`            | `dev-secret-change-in-production` | order-service, client |

`JWT_SECRET` must match between `order-service` and the client, or every
authenticated call returns `Unauthenticated`.

## Running the services outside Docker

The defaults target a local Postgres, so with `postgres` up from compose:

```bash
set -a; . ./.env; set +a
go run ./cmd/inventory-service   # :50052
go run ./cmd/order-service       # :50051
```

Run these from the repo root — `CERT_DIR` defaults to the relative path `certs`.

## Making calls by hand

Both servers register gRPC reflection, so `grpcurl` needs no `.proto` files.
Define the helpers below once per shell (run from the repo root). `grpcurl`
requires its flags *before* the address but takes the method — or
`describe <symbol>` — *after* it, so the helpers sort the arguments for you and
you can pass them in any order.

```bash
# Split args into flags (before the address) and trailing tokens (after it)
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

# inventory-service — mTLS, so we must present a client cert
inv() {
  _grpc_split "$@"
  grpcurl -cacert certs/ca.crt -cert certs/test-client.crt -key certs/test-client.key \
          -servername inventory-service "${_GFLAGS[@]}" localhost:50052 "${_GREST[@]}"
}

# order-service — plaintext, but every RPC except health needs a JWT
export TOKEN=$(make token)
ord() {
  _grpc_split "$@"
  grpcurl -plaintext -H "authorization: Bearer $TOKEN" \
          "${_GFLAGS[@]}" localhost:50051 "${_GREST[@]}"
}
```

Source them from a file if you prefer: `. ./scripts/grpc-helpers.sh`.

### Discovery

```bash
grpcurl -plaintext localhost:50051 list
inv describe inventory.InventoryService
inv describe inventory.UpdateStockRequest
```

### Inventory Service

```bash
# list everything
inv inventory.InventoryService/ListProducts -d '{}'

# paginate, and filter by category
inv inventory.InventoryService/ListProducts -d '{"page_size":2,"category":"electronics"}'

# single product
inv inventory.InventoryService/GetProduct -d '{"id":"prod-001"}'

# read-only availability check
inv inventory.InventoryService/CheckStock -d '{"product_id":"prod-002","requested_quantity":5}'

# mutate stock
inv inventory.InventoryService/UpdateStock \
  -d '{"product_id":"prod-001","quantity_change":-3,"reason":"manual"}'
```

### Order Service

```bash
ord order.OrderService/CreateOrder \
  -d '{"customer_id":"customer-alice","items":[{"product_id":"prod-002","quantity":2}]}'

ord order.OrderService/GetOrder -d '{"id":"<order-id-from-above>"}'

ord order.OrderService/CancelOrder -d '{"id":"<order-id>","reason":"changed my mind"}'
```

`CreateOrder` ignores any `unit_price` you send and uses the price it reads from
inventory-service, so the returned `totalAmount` is server-computed.

### Watching the failure paths

```bash
# no JWT → Unauthenticated
grpcurl -plaintext -d '{"customer_id":"c1","items":[{"product_id":"prod-001","quantity":1}]}' \
  localhost:50051 order.OrderService/CreateOrder

# expired JWT → Unauthenticated
grpcurl -plaintext -H "authorization: Bearer $(make token SUB=bob TTL=-1h)" \
  -d '{"id":"x"}' localhost:50051 order.OrderService/GetOrder

# no client cert → inventory-service drops the connection
grpcurl -cacert certs/ca.crt -servername inventory-service -d '{}' \
  localhost:50052 inventory.InventoryService/ListProducts

# rich error: BadRequest field violation
inv inventory.InventoryService/GetProduct -d '{"id":""}'

# rich error: PreconditionFailure carrying the available quantity
inv inventory.InventoryService/UpdateStock \
  -d '{"product_id":"prod-005","quantity_change":-100,"reason":"manual"}'

# idempotency: run twice, stock moves once
inv inventory.InventoryService/UpdateStock \
  -d '{"product_id":"prod-001","quantity_change":-5,"reason":"test","idempotency_key":"k1"}'
```

### Streaming (needs two terminals)

Terminal 1 — subscribe. This blocks, backed by Postgres `LISTEN`:

```bash
inv inventory.InventoryService/WatchStock -d '{"product_ids":["prod-001"]}'
```

Terminal 2 — trigger an event:

```bash
inv inventory.InventoryService/UpdateStock \
  -d '{"product_id":"prod-001","quantity_change":-3,"reason":"manual_test"}'
```

Terminal 1 prints a `StockEvent` with `oldQuantity`/`newQuantity`. Its
`productName` is empty: `UpdateStock` in `internal/inventory/store.go` sends an
empty name in the `pg_notify` payload.

Pass `{"product_ids":[]}` to watch everything, or add
`"low_stock_threshold":50` to see only events landing at or below that level.

### Checking the database directly

```bash
make psql
# then, at the prompt:
#   SELECT id, name, stock_qty FROM products ORDER BY id;
#   SELECT * FROM stock_operations;
#   SELECT id, customer_id, total_amount, status FROM orders;
```

## Regenerating protobuf code

```bash
make proto   # wraps ./generate.sh, writes into gen/
```
