package admin

import (
	"github.com/Nikemas/cozy_backend/internal/orders"
)

// OrderHistoryData is the part of the order detail page owned by the
// orders-integrity work: the status-change log, the delivery fee line and
// the "refund required" warning. Embedded in OrderDetailData.
type OrderHistoryData struct {
	History          []OrderHistoryRowView
	DeliveryFeeLabel string // "" when the order has no delivery fee
	RefundRequired   bool
	// PaymentUnverified: expired without the bank confirming the payment —
	// check the statement (orders_payment_check.go). CanCheckPayment shows
	// the owner's two outcome buttons.
	PaymentUnverified bool
	CanCheckPayment   bool
}

// OrderHistoryRowView is one order_status_history row as shown in admin.
type OrderHistoryRowView struct {
	DateLabel string
	FromLabel string // "" for the initial 'placed' row
	ToLabel   string
	Actor     string
	Note      string
}

// orderZoneName is the order's delivery zone name in t's language
// (falling back to the Russian name), "" when the order has no zone.
func orderZoneName(t tr, z *orders.OrderDeliveryZone) string {
	if z == nil {
		return ""
	}
	if t.Lang() == "ky" && z.NameKy != "" {
		return z.NameKy
	}
	return z.NameRu
}

func buildOrderHistoryData(t tr, o *orders.Order) OrderHistoryData {
	d := OrderHistoryData{RefundRequired: o.RefundRequired, PaymentUnverified: o.PaymentUnverified}
	if o.DeliveryFee > 0 {
		d.DeliveryFeeLabel = t.Som(o.DeliveryFee)
	}
	for _, h := range o.History {
		row := OrderHistoryRowView{
			DateLabel: h.CreatedAt.Format("02.01.2006 15:04"),
			ToLabel:   orderStatusMetaFor(t, h.ToStatus).Label,
			Actor:     historyActorLabel(t, h),
		}
		if h.FromStatus != nil {
			row.FromLabel = orderStatusMetaFor(t, *h.FromStatus).Label
		}
		if h.Note != nil {
			row.Note = historyNote(t, *h.Note)
		}
		d.History = append(d.History, row)
	}
	return d
}

func historyActorLabel(t tr, h orders.StatusChange) string {
	switch h.ActorType {
	case orders.ActorCustomer:
		return t.T("admin.history.actor_customer")
	case orders.ActorSystem:
		return t.T("admin.history.actor_system")
	case orders.ActorStaff:
		if h.ActorName != nil && *h.ActorName != "" {
			return *h.ActorName
		}
		return t.T("admin.history.actor_staff")
	default:
		return string(h.ActorType)
	}
}

// historyNoteKeyPrefix + a system note code is its locale key.
const historyNoteKeyPrefix = "admin.history.note."

// historyNote shows a status-change note: a system code (orders.Note*)
// in t's language, anything else (a staff note, an old Russian row) as
// written.
func historyNote(t tr, note string) string {
	if key := historyNoteKeyPrefix + note; adminBundle.Has(t.Lang(), key) {
		return t.T(key)
	}
	return note
}
