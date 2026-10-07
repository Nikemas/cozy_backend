package orders

import (
	"context"
	"database/sql"
	"log/slog"

	"github.com/Nikemas/cozy_backend/internal/apperr"
	"github.com/Nikemas/cozy_backend/internal/dbtx"
	"github.com/Nikemas/cozy_backend/internal/staff"
)

// ErrPaymentCheckNotNeeded: the order isn't flagged payment_unverified
// (already resolved, or never was).
var ErrPaymentCheckNotNeeded = apperr.Conflict("payment_check_not_needed",
	"оплата этого заказа уже проверена")

// ResolvePaymentCheck records the owner's check of a payment_unverified
// order against the bank statement and clears the flag. moneyArrived
// means the bank did take the money for this order: the order stays
// cancelled (its stock is already back on sale) and is flagged
// refund_required instead. Owner only, like cancelling an order.
func (s *Service) ResolvePaymentCheck(ctx context.Context, idOrNumber string, moneyArrived bool) (*Order, error) {
	actor, ok := staffActor(ctx)
	if !ok {
		return nil, apperr.Forbidden("forbidden", "действие доступно только сотрудникам").WithVariant("staff_only")
	}
	if actor.Role != staff.RoleOwner {
		return nil, apperr.Forbidden("payment_check_forbidden", "проверить оплату может только владелец")
	}

	var o *Order
	err := dbtx.WithTx(ctx, s.db, func(tx *sql.Tx) error {
		var err error
		o, err = lockOrderTx(ctx, tx, orderKeyPredicate(idOrNumber, 1), idOrNumber)
		if err != nil {
			return err
		}
		if !o.PaymentUnverified {
			return ErrPaymentCheckNotNeeded
		}
		const q = `
			UPDATE orders SET payment_unverified = false, refund_required = refund_required OR $2, updated_at = now()
			WHERE id = $1
			RETURNING refund_required, updated_at`
		if err := tx.QueryRowContext(ctx, q, o.ID, moneyArrived).Scan(&o.RefundRequired, &o.UpdatedAt); err != nil {
			return err
		}
		o.PaymentUnverified = false
		return nil
	})
	if err != nil {
		return nil, err
	}
	slog.InfoContext(ctx, "orders: unverified payment checked against the bank statement",
		"order", o.ID, "staff", actor.StaffID, "money_arrived", moneyArrived)
	return o, nil
}
