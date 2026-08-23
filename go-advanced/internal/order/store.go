// internal/order/store.go
package order

import (
    "context"
    "errors"
    "fmt"
    "time"

    "github.com/jackc/pgx/v5"
    "github.com/jackc/pgx/v5/pgxpool"
    "github.com/google/uuid"
    "google.golang.org/protobuf/types/known/timestamppb"

    pb "github.com/Astraxx04/grpc/go-advanced/gen/order"
)

var ErrNotFound = errors.New("order not found")

type Store struct {
    pool *pgxpool.Pool
}

func NewStore(pool *pgxpool.Pool) *Store {
    return &Store{pool: pool}
}

// CreateOrder inserts an order and its items in a single transaction.
func (s *Store) CreateOrder(ctx context.Context, customerID string, items []*pb.OrderItem, total float64) (*pb.Order, error) {
    tx, err := s.pool.Begin(ctx)
    if err != nil {
        return nil, fmt.Errorf("begin tx: %w", err)
    }
    defer tx.Rollback(ctx)

    orderID := uuid.New().String()
    now := time.Now()

    _, err = tx.Exec(ctx, `
        INSERT INTO orders (id, customer_id, total_amount, status, created_at, updated_at)
        VALUES ($1, $2, $3, 'PENDING', $4, $4)
    `, orderID, customerID, total, now)
    if err != nil {
        return nil, fmt.Errorf("insert order: %w", err)
    }

    for _, item := range items {
        itemID := uuid.New().String()
        _, err = tx.Exec(ctx, `
            INSERT INTO order_items (id, order_id, product_id, quantity, unit_price)
            VALUES ($1, $2, $3, $4, $5)
        `, itemID, orderID, item.ProductId, item.Quantity, item.UnitPrice)
        if err != nil {
            return nil, fmt.Errorf("insert order item: %w", err)
        }
    }

    if err := tx.Commit(ctx); err != nil {
        return nil, fmt.Errorf("commit: %w", err)
    }

    return &pb.Order{
        Id:          orderID,
        CustomerId:  customerID,
        Items:       items,
        TotalAmount: total,
        Status:      pb.Order_PENDING,
        CreatedAt:   timestamppb.New(now),
        UpdatedAt:   timestamppb.New(now),
    }, nil
}

// GetOrder fetches an order with all its items.
func (s *Store) GetOrder(ctx context.Context, id string) (*pb.Order, error) {
    var (
        o         pb.Order
        status    string
        createdAt time.Time
        updatedAt time.Time
    )

    err := s.pool.QueryRow(ctx, `
        SELECT id, customer_id, total_amount, status, created_at, updated_at
        FROM orders WHERE id = $1
    `, id).Scan(&o.Id, &o.CustomerId, &o.TotalAmount, &status, &createdAt, &updatedAt)

    if errors.Is(err, pgx.ErrNoRows) {
        return nil, ErrNotFound
    }
    if err != nil {
        return nil, fmt.Errorf("scan order: %w", err)
    }

    // Convert string status back to enum
    o.Status = pb.Order_OrderStatus(pb.Order_OrderStatus_value[status])
    o.CreatedAt = timestamppb.New(createdAt)
    o.UpdatedAt = timestamppb.New(updatedAt)

    // Fetch items
    rows, err := s.pool.Query(ctx, `
        SELECT product_id, quantity, unit_price
        FROM order_items WHERE order_id = $1
    `, id)
    if err != nil {
        return nil, fmt.Errorf("query items: %w", err)
    }
    defer rows.Close()

    for rows.Next() {
        var item pb.OrderItem
        if err := rows.Scan(&item.ProductId, &item.Quantity, &item.UnitPrice); err != nil {
            return nil, fmt.Errorf("scan item: %w", err)
        }
        o.Items = append(o.Items, &item)
    }

    return &o, nil
}

// UpdateStatus changes an order's status.
func (s *Store) UpdateStatus(ctx context.Context, id, status string) error {
    tag, err := s.pool.Exec(ctx,
        "UPDATE orders SET status = $1, updated_at = NOW() WHERE id = $2",
        status, id,
    )
    if err != nil {
        return fmt.Errorf("update status: %w", err)
    }
    if tag.RowsAffected() == 0 {
        return ErrNotFound
    }
    return nil
}