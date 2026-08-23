// internal/interceptor/logging.go
package interceptor

import (
    "context"
    "log/slog"
    "time"

    "google.golang.org/grpc"
    "google.golang.org/grpc/status"
)

// UnaryServerLogging logs every unary RPC with method, duration, and status.
func UnaryServerLogging(logger *slog.Logger) grpc.UnaryServerInterceptor {
    return func(
        ctx context.Context,
        req any,
        info *grpc.UnaryServerInfo,
        handler grpc.UnaryHandler,  // the actual RPC method
    ) (any, error) {
        start := time.Now()

        // Call the actual RPC handler
        resp, err := handler(ctx, req)

        // Extract gRPC status code
        st, _ := status.FromError(err)
        duration := time.Since(start)

        logger.Info("gRPC call",
            "method", info.FullMethod,    // e.g., "/inventory.InventoryService/GetProduct"
            "duration_ms", duration.Milliseconds(),
            "code", st.Code().String(),   // e.g., "OK", "NotFound"
        )

        return resp, err
    }
}

// StreamServerLogging logs stream lifecycle events.
func StreamServerLogging(logger *slog.Logger) grpc.StreamServerInterceptor {
    return func(
        srv any,
        ss grpc.ServerStream,
        info *grpc.StreamServerInfo,
        handler grpc.StreamHandler,
    ) error {
        start := time.Now()
        logger.Info("gRPC stream started", "method", info.FullMethod)

        err := handler(srv, ss)

        st, _ := status.FromError(err)
        logger.Info("gRPC stream ended",
            "method", info.FullMethod,
            "duration_ms", time.Since(start).Milliseconds(),
            "code", st.Code().String(),
        )

        return err
    }
}