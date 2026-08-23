-- migrations/001_inventory.sql
CREATE TABLE IF NOT EXISTS products (
    id          TEXT PRIMARY KEY,
    name        TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    price       DOUBLE PRECISION NOT NULL,
    stock_qty   INTEGER NOT NULL DEFAULT 0,
    category    TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_products_category ON products(category);

-- Idempotency tracking for stock updates
CREATE TABLE IF NOT EXISTS stock_operations (
    idempotency_key TEXT PRIMARY KEY,
    product_id      TEXT NOT NULL REFERENCES products(id),
    quantity_change  INTEGER NOT NULL,
    result_quantity  INTEGER NOT NULL,
    processed_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Seed data
INSERT INTO products (id, name, description, price, stock_qty, category) VALUES
    ('prod-001', 'Mechanical Keyboard', 'Cherry MX Brown switches', 129.99, 50, 'electronics'),
    ('prod-002', 'USB-C Hub',           '7-port with HDMI',        49.99,  200, 'electronics'),
    ('prod-003', 'Standing Desk Mat',   'Anti-fatigue, 20x36 in',  39.99,  150, 'furniture'),
    ('prod-004', 'Monitor Arm',         'Single, gas spring',      89.99,  75,  'furniture'),
    ('prod-005', 'Webcam 4K',           'Auto-focus, privacy cover', 79.99, 30, 'electronics')
ON CONFLICT (id) DO NOTHING;