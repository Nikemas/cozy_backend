DROP INDEX IF EXISTS idx_orders_payment_unverified;
ALTER TABLE orders DROP COLUMN IF EXISTS payment_unverified;
