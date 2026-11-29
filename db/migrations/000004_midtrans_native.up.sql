ALTER TABLE orders ADD COLUMN recurring_requested BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE orders ADD COLUMN recurring_start_at TIMESTAMPTZ;
ALTER TABLE payments ADD COLUMN promo_code TEXT;
CREATE TABLE midtrans_subscriptions (
    order_id UUID PRIMARY KEY REFERENCES orders(id) ON DELETE RESTRICT,
    provider_subscription_id TEXT UNIQUE,
    status TEXT NOT NULL CHECK (status IN ('uncertain','active','inactive')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
