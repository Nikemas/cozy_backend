-- fix/payment-expiry-verify: payment_unverified marks an online order the
-- pending-payment expiry job cancelled without the provider confirming the
-- payment's outcome (Bakai's OpenBanking API has no status query, and its
-- callbacks are known to go missing). The bank may still have taken the
-- money, so staff check it against the bank statement and clear the flag
-- in admin — setting refund_required if the money did arrive.
ALTER TABLE orders ADD COLUMN payment_unverified BOOLEAN NOT NULL DEFAULT false;

-- The admin "check payment" filter reads only flagged rows.
CREATE INDEX idx_orders_payment_unverified ON orders (created_at DESC)
  WHERE payment_unverified;
