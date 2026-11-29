CREATE TABLE promo_codes (
    code VARCHAR(32) PRIMARY KEY,
    percent_off INTEGER NOT NULL CHECK (percent_off BETWEEN 1 AND 99),
    min_subtotal BIGINT NOT NULL CHECK (min_subtotal >= 1),
    max_discount BIGINT NOT NULL CHECK (max_discount > 0),
    active BOOLEAN NOT NULL DEFAULT TRUE
);
INSERT INTO promo_codes(code, percent_off, min_subtotal, max_discount)
VALUES ('WELCOME10', 10, 50000, 20000);

ALTER TABLE orders ADD COLUMN subtotal BIGINT;
UPDATE orders SET subtotal = amount;
ALTER TABLE orders ALTER COLUMN subtotal SET NOT NULL;
ALTER TABLE orders ADD COLUMN discount_amount BIGINT NOT NULL DEFAULT 0;
ALTER TABLE orders ADD COLUMN promo_code VARCHAR(32) REFERENCES promo_codes(code);
ALTER TABLE orders ADD COLUMN subscription_plan VARCHAR(32);
ALTER TABLE orders ADD COLUMN subscription_days INTEGER;
ALTER TABLE orders ADD CONSTRAINT orders_pricing_check
    CHECK (subtotal > 0 AND discount_amount >= 0 AND amount = subtotal - discount_amount
        AND (promo_code IS NOT NULL OR discount_amount = 0));
ALTER TABLE orders ADD CONSTRAINT orders_subscription_check
    CHECK ((subscription_plan IS NULL AND subscription_days IS NULL) OR
           (subscription_plan IS NOT NULL AND subscription_days IS NOT NULL AND subscription_days > 0));
