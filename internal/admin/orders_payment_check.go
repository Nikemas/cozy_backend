// orders_payment_check.go: the owner's "check the payment against the
// bank statement" action for an order the pending-payment expiry job
// cancelled without the bank confirming the outcome (orders.payment_unverified,
// see payments.ExpirePending).
package admin

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/Nikemas/cozy_backend/internal/apperr"
	"github.com/Nikemas/cozy_backend/internal/orders"
	"github.com/Nikemas/cozy_backend/internal/staff"
)

// Form values of POST /admin/orders/{id}/payment-check.
const (
	paymentCheckArrived    = "arrived"     // the money is on the statement
	paymentCheckNotArrived = "not_arrived" // no such payment on the statement
)

// paymentCheckResolver is the optional part of adminOrdersService behind
// the payment check (*orders.Service implements it); a separate interface
// so the screens' existing fakes don't have to.
type paymentCheckResolver interface {
	ResolvePaymentCheck(ctx context.Context, idOrNumber string, moneyArrived bool) (*orders.Order, error)
}

// orderPaymentCheck handles POST /admin/orders/{id}/payment-check (owner).
func (h *handlers) orderPaymentCheck(w http.ResponseWriter, r *http.Request) {
	st, _ := staff.FromContext(r.Context())
	id := r.PathValue("id")
	detailURL := "/admin/orders/" + id

	if st == nil || st.Role != staff.RoleOwner {
		redirectWithToast(w, r, detailURL, toastKey("payment_check_forbidden"))
		return
	}
	if err := r.ParseForm(); err != nil {
		redirectWithToast(w, r, detailURL, toastKey("form_error"))
		return
	}
	outcome := r.FormValue("outcome")
	if outcome != paymentCheckArrived && outcome != paymentCheckNotArrived {
		redirectWithToast(w, r, detailURL, toastKey("form_error"))
		return
	}
	resolver, ok := h.ordersSvc.(paymentCheckResolver)
	if !ok {
		redirectWithToast(w, r, detailURL, toastKey("payment_check_failed"))
		return
	}

	moneyArrived := outcome == paymentCheckArrived
	if _, err := resolver.ResolvePaymentCheck(r.Context(), id, moneyArrived); err != nil {
		f := toastForErr(err)
		var appErr *apperr.AppError
		if !errors.As(err, &appErr) {
			slog.ErrorContext(r.Context(), "admin: payment check failed", "order_id", id, "err", err)
			f = toastKey("payment_check_failed")
		}
		redirectWithToast(w, r, detailURL, f)
		return
	}
	if moneyArrived {
		redirectWithToast(w, r, detailURL, toastKey("payment_check_refund"))
		return
	}
	redirectWithToast(w, r, detailURL, toastKey("payment_check_done"))
}
