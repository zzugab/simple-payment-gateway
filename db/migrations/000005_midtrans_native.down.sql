DROP TABLE midtrans_subscriptions;
ALTER TABLE payments DROP COLUMN promo_code;
ALTER TABLE orders DROP COLUMN recurring_start_at, DROP COLUMN recurring_requested;
