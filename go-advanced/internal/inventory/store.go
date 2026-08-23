// internal/inventory/store.go
package inventory

import (
    "context"
    "errors"
    "fmt"
    "time"

    "github.com/jackc/pgx/v5"
    "github.com/jackc/pgx/v5/pgxpool"
    "google.golang.org/protobuf/types/known/timestamppb"

    pb "github.com/Astraxx04/grpc/go-advanced/gen/inventory"
)

var (
    ErrNotFound         = errors.New("product not found")
    ErrInsufficientStock = errors.New("insufficient stock")
    ErrAlreadyProcessed  = errors.New("idempotency key already processed")
)

type Store struct {
    pool *pgxpool.Pool
}

func NewStore(pool *pgxpool.Pool) *Store {
    return &Store{pool: pool}
}

// GetProduct fetches a single product by ID.
// The context carries the gRPC deadline — pgx respects it automatically.
func (s *Store) GetProduct(ctx context.Context, id string) (*pb.Product, error) {
    row := s.pool.QueryRow(ctx, `
        SELECT id, name, description, price, stock_qty, category, created_at, updated_at
        FROM products WHERE id = $1
    `, id)

    var (
        p         pb.Product
        createdAt time.Time
        updatedAt time.Time
    )

    err := row.Scan(
        &p.Id, &p.Name, &p.Description, &p.Price,
        &p.StockQuantity, &p.Category, &createdAt, &updatedAt,
    )
    if errors.Is(err, pgx.ErrNoRows) {
        return nil, ErrNotFound
    }
    if err != nil {
        return nil, fmt.Errorf("scan product: %w", err)
    }

    // Convert Go time.Time → protobuf Timestamp
    p.CreatedAt = timestamppb.New(createdAt)
    p.UpdatedAt = timestamppb.New(updatedAt)
    return &p, nil
}

// ListProducts returns a page of products with cursor-based pagination.
func (s *Store) ListProducts(ctx context.Context, pageSize int32, pageToken, category string) ([]*pb.Product, string, int32, error) {
    if pageSize <= 0 || pageSize > 100 {
        pageSize = 20
    }

    // pageToken is the last-seen product ID (empty string for first page)
    // We fetch pageSize+1 rows: if we get more than pageSize, there's a next page
    args := []any{pageSize + 1, pageToken}
    query := `
        SELECT id, name, description, price, stock_qty, category, created_at, updated_at
        FROM products
        WHERE id > $2
    `
    if category != "" {
        query += " AND category = $3"
        args = append(args, category)
    }
    query += " ORDER BY id ASC LIMIT $1"

    rows, err := s.pool.Query(ctx, query, args...)
    if err != nil {
        return nil, "", 0, fmt.Errorf("query products: %w", err)
    }
    defer rows.Close()

    var products []*pb.Product
    for rows.Next() {
        var (
            p         pb.Product
            createdAt time.Time
            updatedAt time.Time
        )
        if err := rows.Scan(
            &p.Id, &p.Name, &p.Description, &p.Price,
            &p.StockQuantity, &p.Category, &createdAt, &updatedAt,
        ); err != nil {
            return nil, "", 0, fmt.Errorf("scan product row: %w", err)
        }
        p.CreatedAt = timestamppb.New(createdAt)
        p.UpdatedAt = timestamppb.New(updatedAt)
        products = append(products, &p)
    }

    // Determine next page token
    var nextToken string
    if len(products) > int(pageSize) {
        // More rows exist — trim the extra and use the last returned ID as cursor
        products = products[:pageSize]
        nextToken = products[len(products)-1].Id
    }

    // Get total count (for informational purposes — in production,
    // consider caching this or making it optional since COUNT is expensive)
    var total int32
    countQuery := "SELECT COUNT(*) FROM products"
    if category != "" {
        countQuery += " WHERE category = $1"
        _ = s.pool.QueryRow(ctx, countQuery, category).Scan(&total)
    } else {
        _ = s.pool.QueryRow(ctx, countQuery).Scan(&total)
    }

    return products, nextToken, total, nil
}

// UpdateStock atomically changes stock with idempotency protection.
// This is the most important method — it uses a transaction to ensure
// the stock check and update happen atomically.
func (s *Store) UpdateStock(ctx context.Context, productID string, change int32, reason, idempotencyKey string) (int32, error) {
    tx, err := s.pool.Begin(ctx)
    if err != nil {
        return 0, fmt.Errorf("begin tx: %w", err)
    }
    // Rollback is a no-op if tx is already committed
    defer tx.Rollback(ctx)

    // Step 1: Check idempotency key
    if idempotencyKey != "" {
        var existingResult int32
        err := tx.QueryRow(ctx,
            "SELECT result_quantity FROM stock_operations WHERE idempotency_key = $1",
            idempotencyKey,
        ).Scan(&existingResult)

        if err == nil {
            // Already processed — return cached result (idempotent!)
            return existingResult, ErrAlreadyProcessed
        }
        if !errors.Is(err, pgx.ErrNoRows) {
            return 0, fmt.Errorf("check idempotency: %w", err)
        }
    }

    // Step 2: Lock the row and get current stock
    // SELECT ... FOR UPDATE acquires a row-level lock within this transaction.
    // Any other transaction trying to update the same row will block until
    // this transaction commits or rolls back. This prevents race conditions
    // where two concurrent orders both read stock=1 and both try to decrement.
    var currentStock int32
    err = tx.QueryRow(ctx,
        "SELECT stock_qty FROM products WHERE id = $1 FOR UPDATE",
        productID,
    ).Scan(&currentStock)

    if errors.Is(err, pgx.ErrNoRows) {
        return 0, ErrNotFound
    }
    if err != nil {
        return 0, fmt.Errorf("lock product row: %w", err)
    }

    // Step 3: Validate the change
    newStock := currentStock + change
    if newStock < 0 {
        return currentStock, ErrInsufficientStock
    }

    // Step 4: Apply the update
    _, err = tx.Exec(ctx,
        "UPDATE products SET stock_qty = $1, updated_at = NOW() WHERE id = $2",
        newStock, productID,
    )
    if err != nil {
        return 0, fmt.Errorf("update stock: %w", err)
    }

    // Step 5: Record the operation for idempotency
    if idempotencyKey != "" {
        _, err = tx.Exec(ctx, `
            INSERT INTO stock_operations (idempotency_key, product_id, quantity_change, result_quantity)
            VALUES ($1, $2, $3, $4)
        `, idempotencyKey, productID, change, newStock)
        if err != nil {
            return 0, fmt.Errorf("record operation: %w", err)
        }
    }

    // Step 6: Notify listeners (for WatchStock streaming)
    // NOTIFY sends a message on a PostgreSQL channel that LISTEN clients receive.
    // This is how we push real-time stock changes to the streaming RPC.
    _, err = tx.Exec(ctx,
        "SELECT pg_notify('stock_changes', $1)",
        fmt.Sprintf("%s|%s|%d|%d|%s", productID, "", currentStock, newStock, reason),
    )
    if err != nil {
        return 0, fmt.Errorf("notify: %w", err)
    }

    if err := tx.Commit(ctx); err != nil {
        return 0, fmt.Errorf("commit: %w", err)
    }

    return newStock, nil
}

// CheckStock is a read-only check (no locking needed).
func (s *Store) CheckStock(ctx context.Context, productID string, requested int32) (bool, int32, error) {
    var current int32
    err := s.pool.QueryRow(ctx,
        "SELECT stock_qty FROM products WHERE id = $1", productID,
    ).Scan(&current)

    if errors.Is(err, pgx.ErrNoRows) {
        return false, 0, ErrNotFound
    }
    if err != nil {
        return false, 0, err
    }

    return current >= requested, current, nil
}