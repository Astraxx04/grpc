// internal/order/server.go
package order

import (
    "context"
    "errors"
    "fmt"
    "log/slog"

    "github.com/google/uuid"
    "google.golang.org/grpc/codes"
    "google.golang.org/grpc/metadata"
    "google.golang.org/grpc/status"

    invpb "github.com/Astraxx04/grpc/go-advanced/gen/inventory"
    pb "github.com/Astraxx04/grpc/go-advanced/gen/order"
)

type Server struct {
    pb.UnimplementedOrderServiceServer
    store        *Store
    inventoryClient invpb.InventoryServiceClient // gRPC client to Inventory Service
    logger       *slog.Logger
}

func NewServer(store *Store, invClient invpb.InventoryServiceClient, logger *slog.Logger) *Server {
    return &Server{
        store:           store,
        inventoryClient: invClient,
        logger:          logger,
    }
}

// CreateOrder demonstrates the full service-to-service flow:
// 1. Validate input
// 2. Check stock for each item (calls Inventory Service)
// 3. Reserve stock (calls Inventory Service)
// 4. Create the order in our database
// 5. If DB insert fails, compensate by releasing reserved stock
func (s *Server) CreateOrder(ctx context.Context, req *pb.CreateOrderRequest) (*pb.CreateOrderResponse, error) {
    if req.CustomerId == "" || len(req.Items) == 0 {
        return nil, status.Error(codes.InvalidArgument, "customer_id and at least one item required")
    }

    // ---- Step 1: Validate and price each item ----
    var totalAmount float64
    for i, item := range req.Items {
        if item.ProductId == "" || item.Quantity <= 0 {
            return nil, status.Errorf(codes.InvalidArgument,
                "item[%d]: product_id and positive quantity required", i)
        }

        // Call Inventory Service to check stock AND get the current price.
        // The context from the gRPC call is passed through — this propagates
        // the client's deadline to the downstream service automatically.
        product, err := s.inventoryClient.GetProduct(ctx, &invpb.GetProductRequest{
            Id: item.ProductId,
        })
        if err != nil {
            // Translate the downstream error for our client
            st, _ := status.FromError(err)
            if st.Code() == codes.NotFound {
                return nil, status.Errorf(codes.InvalidArgument,
                    "item[%d]: product %q not found", i, item.ProductId)
            }
            s.logger.Error("GetProduct failed", "product_id", item.ProductId, "error", err)
            return nil, status.Errorf(codes.Internal, "failed to verify product %q", item.ProductId)
        }

        // Use the server's price (never trust the client's price)
        item.UnitPrice = product.Price
        totalAmount += product.Price * float64(item.Quantity)

        // Check stock availability
        stockResp, err := s.inventoryClient.CheckStock(ctx, &invpb.CheckStockRequest{
            ProductId:         item.ProductId,
            RequestedQuantity: item.Quantity,
        })
        if err != nil {
            s.logger.Error("CheckStock failed", "error", err)
            return nil, status.Errorf(codes.Internal, "stock check failed for %q", item.ProductId)
        }
        if !stockResp.Available {
            return nil, status.Errorf(codes.FailedPrecondition,
                "insufficient stock for %q: requested %d, available %d",
                item.ProductId, item.Quantity, stockResp.CurrentStock)
        }
    }

    // ---- Step 2: Reserve stock (decrement) for each item ----
    // We generate idempotency keys so retries don't double-decrement
    orderID := uuid.New().String()
    var reservedItems []reservedItem

    for _, item := range req.Items {
        idempotencyKey := fmt.Sprintf("order-%s-item-%s", orderID, item.ProductId)

        _, err := s.inventoryClient.UpdateStock(ctx, &invpb.UpdateStockRequest{
            ProductId:      item.ProductId,
            QuantityChange: -item.Quantity, // negative = decrement
            Reason:         "order_placed",
            IdempotencyKey: idempotencyKey,
        })
        if err != nil {
            // Compensate: release stock for items we already reserved
            s.compensateStock(ctx, reservedItems, orderID)
            return nil, status.Errorf(codes.Internal,
                "failed to reserve stock for %q: %v", item.ProductId, err)
        }

        reservedItems = append(reservedItems, reservedItem{
            productID: item.ProductId,
            quantity:  item.Quantity,
        })
    }

    // ---- Step 3: Create the order in our database ----
    order, err := s.store.CreateOrder(ctx, req.CustomerId, req.Items, totalAmount)
    if err != nil {
        // DB failed after stock was reserved — compensate
        s.compensateStock(ctx, reservedItems, orderID)
        s.logger.Error("CreateOrder DB failed, compensated stock", "error", err)
        return nil, status.Errorf(codes.Internal, "failed to create order")
    }

    // Override the generated ID with our pre-generated one
    // (In production, you'd pass orderID into store.CreateOrder)
    s.logger.Info("Order created", "order_id", order.Id, "total", totalAmount)

    return &pb.CreateOrderResponse{Order: order}, nil
}

type reservedItem struct {
    productID string
    quantity  int32
}

// compensateStock releases stock that was reserved before a failure.
// This is the "compensating transaction" pattern — since we can't do
// a distributed transaction across two services, we manually undo.
func (s *Server) compensateStock(ctx context.Context, items []reservedItem, orderID string) {
    for _, item := range items {
        _, err := s.inventoryClient.UpdateStock(ctx, &invpb.UpdateStockRequest{
            ProductId:      item.productID,
            QuantityChange: item.quantity, // positive = re-add
            Reason:         "order_compensation",
            IdempotencyKey: fmt.Sprintf("compensate-%s-item-%s", orderID, item.productID),
        })
        if err != nil {
            // Log but don't fail — compensation is best-effort.
            // In production, you'd push this to a dead-letter queue for manual resolution.
            s.logger.Error("compensation failed",
                "product_id", item.productID,
                "quantity", item.quantity,
                "error", err,
            )
        }
    }
}

func (s *Server) GetOrder(ctx context.Context, req *pb.GetOrderRequest) (*pb.Order, error) {
    if req.Id == "" {
        return nil, status.Error(codes.InvalidArgument, "order ID is required")
    }

    // Extract metadata for logging/tracing
    md, _ := metadata.FromIncomingContext(ctx)
    requestID := ""
    if vals := md.Get("x-request-id"); len(vals) > 0 {
        requestID = vals[0]
    }

    order, err := s.store.GetOrder(ctx, req.Id)
    if errors.Is(err, ErrNotFound) {
        return nil, status.Errorf(codes.NotFound, "order %q not found", req.Id)
    }
    if err != nil {
        s.logger.Error("GetOrder failed", "order_id", req.Id, "request_id", requestID, "error", err)
        return nil, status.Errorf(codes.Internal, "internal error")
    }

    return order, nil
}

func (s *Server) CancelOrder(ctx context.Context, req *pb.CancelOrderRequest) (*pb.CancelOrderResponse, error) {
    // Fetch the order
    order, err := s.store.GetOrder(ctx, req.Id)
    if errors.Is(err, ErrNotFound) {
        return nil, status.Errorf(codes.NotFound, "order %q not found", req.Id)
    }
    if err != nil {
        return nil, status.Errorf(codes.Internal, "internal error")
    }

    if order.Status != pb.Order_PENDING {
        return nil, status.Errorf(codes.FailedPrecondition,
            "can only cancel PENDING orders; current status is %s", order.Status)
    }

    // Release stock for each item
    for _, item := range order.Items {
        _, err := s.inventoryClient.UpdateStock(ctx, &invpb.UpdateStockRequest{
            ProductId:      item.ProductId,
            QuantityChange: item.Quantity, // positive = re-add
            Reason:         "order_cancelled",
            IdempotencyKey: fmt.Sprintf("cancel-%s-item-%s", req.Id, item.ProductId),
        })
        if err != nil {
            s.logger.Error("stock release failed during cancel", "error", err)
            // Continue trying to release other items
        }
    }

    // Update order status
    if err := s.store.UpdateStatus(ctx, req.Id, "CANCELLED"); err != nil {
        return nil, status.Errorf(codes.Internal, "failed to update order status")
    }

    order.Status = pb.Order_CANCELLED
    return &pb.CancelOrderResponse{Success: true, Order: order}, nil
}