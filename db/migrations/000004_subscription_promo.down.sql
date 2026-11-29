ALTER TABLE orders DROP CONSTRAINT orders_subscription_check;
ALTER TABLE orders DROP CONSTRAINT orders_pricing_check;
ALTER TABLE orders DROP COLUMN subscription_days, DROP COLUMN subscription_plan,
    DROP COLUMN promo_code, DROP COLUMN discount_amount, DROP COLUMN subtotal;
DROP TABLE promo_codes;
