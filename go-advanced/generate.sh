#!/bin/bash
# generate.sh
set -e

# Clean old generated code
rm -rf gen/
mkdir -p gen/inventory gen/order

# Generate Inventory service
protoc \
  --proto_path=proto \
  --go_out=gen --go_opt=paths=source_relative \
  --go-grpc_out=gen --go-grpc_opt=paths=source_relative \
  proto/inventory/inventory.proto

# Generate Order service
protoc \
  --proto_path=proto \
  --go_out=gen --go_opt=paths=source_relative \
  --go-grpc_out=gen --go-grpc_opt=paths=source_relative \
  proto/order/order.proto

echo "Code generation complete."
echo "Generated files:"
find gen/ -name "*.go" | sort