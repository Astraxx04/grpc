// internal/inventory/server.go
package inventory

import (
    "context"
    "errors"
    "fmt"
    "log/slog"
    "strings"
    "strconv"

    "github.com/jackc/pgx/v5/pgxpool"
    "google.golang.org/grpc/codes"
    "google.golang.org/grpc/status"
    "google.golang.org/protobuf/types/known/timestamppb"

    // Rich error details
    "google.golang.org/genproto/googleapis/rpc/errdetails"

    pb "github.com/Astraxx04/grpc/go-advanced/gen/inventory"
)

type Server struct {
    pb.UnimplementedInventoryServiceServer // embed for forward compatibility
    store  *Store
    pool   *pgxpool.Pool
    logger *slog.Logger
}

func NewServer(pool *pgxpool.Pool, logger *slog.Logger) *Server {
    return &Server{
        store:  NewStore(pool),
        pool:   pool,
        logger: logger,
    }
}

func (s *Server) GetProduct(ctx context.Context, req *pb.GetProductRequest) (*pb.Product, error) {
    if req.Id == "" {
        // Return a rich error with field violation details
        st := status.New(codes.InvalidArgument, "product ID is required")
        st, _ = st.WithDetails(&errdetails.BadRequest{
            FieldViolations: []*errdetails.BadRequest_FieldViolation{
                {Field: "id", Description: "must not be empty"},
            },
        })
        return nil, st.Err()
    }

    product, err := s.store.GetProduct(ctx, req.Id)
    if errors.Is(err, ErrNotFound) {
        // Standard gRPC NOT_FOUND with a helpful message
        return nil, status.Errorf(codes.NotFound, "product %q not found", req.Id)
    }
    if err != nil {
        s.logger.Error("GetProduct failed", "product_id", req.Id, "error", err)
        return nil, status.Errorf(codes.Internal, "internal error")
    }

    return product, nil
}

func (s *Server) ListProducts(ctx context.Context, req *pb.ListProductsRequest) (*pb.ListProductsResponse, error) {
    products, nextToken, total, err := s.store.ListProducts(
        ctx, req.PageSize, req.PageToken, req.Category,
    )
    if err != nil {
        s.logger.Error("ListProducts failed", "error", err)
        return nil, status.Errorf(codes.Internal, "internal error")
    }

    return &pb.ListProductsResponse{
        Products:      products,
        NextPageToken: nextToken,
        TotalCount:    total,
    }, nil
}

func (s *Server) CheckStock(ctx context.Context, req *pb.CheckStockRequest) (*pb.CheckStockResponse, error) {
    if req.ProductId == "" {
        return nil, status.Error(codes.InvalidArgument, "product_id is required")
    }
    if req.RequestedQuantity <= 0 {
        return nil, status.Error(codes.InvalidArgument, "requested_quantity must be positive")
    }

    available, current, err := s.store.CheckStock(ctx, req.ProductId, req.RequestedQuantity)
    if errors.Is(err, ErrNotFound) {
        return nil, status.Errorf(codes.NotFound, "product %q not found", req.ProductId)
    }
    if err != nil {
        s.logger.Error("CheckStock failed", "error", err)
        return nil, status.Errorf(codes.Internal, "internal error")
    }

    return &pb.CheckStockResponse{
        Available:    available,
        CurrentStock: current,
    }, nil
}

func (s *Server) UpdateStock(ctx context.Context, req *pb.UpdateStockRequest) (*pb.UpdateStockResponse, error) {
    if req.ProductId == "" || req.QuantityChange == 0 {
        return nil, status.Error(codes.InvalidArgument, "product_id and non-zero quantity_change required")
    }

    newQty, err := s.store.UpdateStock(
        ctx, req.ProductId, req.QuantityChange, req.Reason, req.IdempotencyKey,
    )

    if errors.Is(err, ErrAlreadyProcessed) {
        // Idempotent: return success with the cached result
        s.logger.Info("idempotent replay", "key", req.IdempotencyKey)
        return &pb.UpdateStockResponse{Success: true, NewQuantity: newQty}, nil
    }
    if errors.Is(err, ErrNotFound) {
        return nil, status.Errorf(codes.NotFound, "product %q not found", req.ProductId)
    }
    if errors.Is(err, ErrInsufficientStock) {
        // Rich error: tell the caller exactly how much stock is available
        st := status.New(codes.FailedPrecondition, "insufficient stock")
        st, _ = st.WithDetails(&errdetails.PreconditionFailure{
            Violations: []*errdetails.PreconditionFailure_Violation{
                {
                    Type:        "STOCK_CHECK",
                    Subject:     req.ProductId,
                    Description: fmt.Sprintf("requested %d but only %d available", -req.QuantityChange, newQty),
                },
            },
        })
        return nil, st.Err()
    }
    if err != nil {
        s.logger.Error("UpdateStock failed", "error", err)
        return nil, status.Errorf(codes.Internal, "internal error")
    }

    return &pb.UpdateStockResponse{Success: true, NewQuantity: newQty}, nil
}

// WatchStock is a server-streaming RPC that pushes real-time stock changes
// using PostgreSQL LISTEN/NOTIFY.
func (s *Server) WatchStock(req *pb.WatchStockRequest, stream pb.InventoryService_WatchStockServer) error {
    ctx := stream.Context()

    // Acquire a dedicated connection for LISTEN (can't share pooled connections for this)
    conn, err := s.pool.Acquire(ctx)
    if err != nil {
        return status.Errorf(codes.Internal, "acquire connection: %v", err)
    }
    defer conn.Release()

    // Subscribe to the stock_changes channel
    _, err = conn.Exec(ctx, "LISTEN stock_changes")
    if err != nil {
        return status.Errorf(codes.Internal, "listen: %v", err)
    }

    s.logger.Info("WatchStock started", "product_ids", req.ProductIds)

    // Build a set for fast filtering
    watchSet := make(map[string]bool)
    for _, id := range req.ProductIds {
        watchSet[id] = true
    }

    for {
        // WaitForNotification blocks until a NOTIFY arrives or context is cancelled
        notification, err := conn.Conn().WaitForNotification(ctx)
        if err != nil {
            if ctx.Err() != nil {
                // Client disconnected or deadline exceeded — normal termination
                return nil
            }
            return status.Errorf(codes.Internal, "wait for notification: %v", err)
        }

        // Parse the notification payload: "productID|productName|oldQty|newQty|reason"
        parts := strings.SplitN(notification.Payload, "|", 5)
        if len(parts) < 5 {
            continue
        }

        productID := parts[0]

        // Filter: skip if we're watching specific products and this isn't one of them
        if len(watchSet) > 0 && !watchSet[productID] {
            continue
        }

        oldQty, _ := strconv.Atoi(parts[2])
        newQty, _ := strconv.Atoi(parts[3])

        // Filter: skip if above the low-stock threshold
        if req.LowStockThreshold > 0 && int32(newQty) > req.LowStockThreshold {
            continue
        }

        event := &pb.StockEvent{
            ProductId:   productID,
            ProductName: parts[1],
            OldQuantity: int32(oldQty),
            NewQuantity: int32(newQty),
            Reason:      parts[4],
            Timestamp:   timestamppb.Now(),
        }

        // Send the event to the client
        if err := stream.Send(event); err != nil {
            return err // client disconnected
        }
    }
}