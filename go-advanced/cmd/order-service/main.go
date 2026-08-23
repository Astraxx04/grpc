// cmd/order-service/main.go
package main

import (
    "context"
    "log/slog"
    "net"
    "os"
    "os/signal"
    "path/filepath"
    "syscall"
    "time"

    "google.golang.org/grpc"
    "google.golang.org/grpc/health"
    healthpb "google.golang.org/grpc/health/grpc_health_v1"
    "google.golang.org/grpc/keepalive"
    "google.golang.org/grpc/reflection"

    invpb "github.com/Astraxx04/grpc/go-advanced/gen/inventory"
    ordpb "github.com/Astraxx04/grpc/go-advanced/gen/order"
    authpkg "github.com/Astraxx04/grpc/go-advanced/internal/auth"
    "github.com/Astraxx04/grpc/go-advanced/internal/db"
    "github.com/Astraxx04/grpc/go-advanced/internal/interceptor"
    ordersvc "github.com/Astraxx04/grpc/go-advanced/internal/order"
)

// env returns the value of key, or def when unset/empty.
func env(key, def string) string {
    if v := os.Getenv(key); v != "" {
        return v
    }
    return def
}

func main() {
    logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

    // ---- Database ----
    ctx := context.Background()
    pool, err := db.NewPool(ctx, os.Getenv("DATABASE_URL"))
    if err != nil {
        logger.Error("failed to connect to database", "error", err)
        os.Exit(1)
    }
    defer pool.Close()

    // ---- Connect to Inventory Service (as a gRPC client) ----
    certDir := env("CERT_DIR", "certs")
    inventoryAddr := env("INVENTORY_ADDR", "localhost:50052")
    inventoryServerName := env("INVENTORY_SERVER_NAME", "inventory-service")

    clientTLS, err := authpkg.LoadClientTLS(
        filepath.Join(certDir, "order-client.crt"),
        filepath.Join(certDir, "order-client.key"),
        filepath.Join(certDir, "ca.crt"),
        inventoryServerName, // must match server cert's SAN
    )
    if err != nil {
        logger.Error("failed to load client TLS", "error", err)
        os.Exit(1)
    }

    inventoryConn, err := grpc.NewClient(
        inventoryAddr,              // Inventory Service address
        grpc.WithTransportCredentials(clientTLS),
        grpc.WithChainUnaryInterceptor(
            interceptor.UnaryClientMetadataForward(), // forward trace headers
        ),
        // Default timeout for all calls to this service
        grpc.WithDefaultCallOptions(
            grpc.WaitForReady(true), // queue RPCs while reconnecting instead of failing immediately
        ),
        grpc.WithKeepaliveParams(keepalive.ClientParameters{
            Time:                30 * time.Second,  // ping every 30s
            Timeout:             10 * time.Second,   // wait 10s for ack
            PermitWithoutStream: true,
        }),
    )
    if err != nil {
        logger.Error("failed to connect to inventory service", "error", err)
        os.Exit(1)
    }
    defer inventoryConn.Close()

    inventoryClient := invpb.NewInventoryServiceClient(inventoryConn)

    // ---- JWT Validator (for external clients) ----
    jwtSecret := os.Getenv("JWT_SECRET")
    if jwtSecret == "" {
        jwtSecret = "dev-secret-change-in-production"
    }
    jwtValidator := authpkg.NewJWTValidator(jwtSecret, "grpc-demo")

    // ---- gRPC Server ----
    server := grpc.NewServer(
        // No mTLS here — external clients connect with TLS (server-side only) + JWT
        grpc.ChainUnaryInterceptor(
            interceptor.UnaryServerRecovery(logger),
            interceptor.UnaryServerLogging(logger),
            interceptor.UnaryServerAuth(jwtValidator),
        ),
    )

    // Register the order service
    orderStore := ordersvc.NewStore(pool)
    orderServer := ordersvc.NewServer(orderStore, inventoryClient, logger)
    ordpb.RegisterOrderServiceServer(server, orderServer)

    // Health + reflection
    healthServer := health.NewServer()
    healthpb.RegisterHealthServer(server, healthServer)
    healthServer.SetServingStatus("order.OrderService", healthpb.HealthCheckResponse_SERVING)
    reflection.Register(server)

    // ---- Listen ----
    addr := ":" + env("GRPC_PORT", "50051")
    lis, err := net.Listen("tcp", addr)
    if err != nil {
        logger.Error("failed to listen", "error", err)
        os.Exit(1)
    }

    // ---- Graceful Shutdown ----
    go func() {
        sigCh := make(chan os.Signal, 1)
        signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
        <-sigCh
        logger.Info("shutting down order service")
        healthServer.SetServingStatus("order.OrderService", healthpb.HealthCheckResponse_NOT_SERVING)
        server.GracefulStop()
    }()

    logger.Info("Order Service listening", "addr", addr, "inventory_addr", inventoryAddr)
    if err := server.Serve(lis); err != nil {
        logger.Error("server failed", "error", err)
    }
}