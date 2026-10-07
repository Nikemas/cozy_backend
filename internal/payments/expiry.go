package payments

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"

	"github.com/Nikemas/cozy_backend/internal/apperr"
	"github.com/Nikemas/cozy_backend/internal/dbtx"
	"github.com/Nikemas/cozy_backend/internal/orders"
)

// expiryBatch bounds one ExpirePending pass; the next tick picks up the rest.
const expiryBatch = 100

// DefaultExpiryInterval is how often RunPendingExpiry scans.
const DefaultExpiryInterval = time.Minute

// unpaidExpiredCond selects open online orders ($1 = TTL seconds) whose
// latest payment attempt was abandoned: still pending TTL after it was
// opened, or failed TTL ago and never retried. An order with no payments
// row at all (can't normally happen) ages from its own created_at.
const unpaidExpiredCond = `
	o.status = 'placed' AND o.payment_method = 'online_card' AND o.payment_status IN ('pending', 'failed')
	AND COALESCE(
		(SELECT CASE WHEN p.status = 'pending' THEN p.created_at ELSE p.updated_at END
		 FROM payments p WHERE p.order_id = o.id
		 ORDER BY p.created_at DESC, p.id DESC LIMIT 1),
		o.created_at) < now() - make_interval(secs => $1)`

// ExpirePending cancels every online order whose latest payment attempt
// was abandoned for longer than ttl — the customer left the bank page (no
// callback will come) or a declined payment was never retried — returning
// the reserved stock. Before cancelling it asks the provider how a still
// pending attempt ended (expireOne): a payment whose callback was lost is
// applied as paid instead, and one the provider can't vouch for is
// cancelled with orders.payment_unverified set. Only the latest attempt counts, so a retry restarts
// the clock. Each order is handled in its own transaction under the same
// order-row lock callbacks and retries take, so a racing callback or retry
// is applied exactly once either way; a "paid" arriving after expiry flags
// the order refund_required (see HandleCallback). Returns how many orders
// were expired.
func (s *Service) ExpirePending(ctx context.Context, ttl time.Duration) (int, error) {
	q := `SELECT o.id FROM orders o WHERE` + unpaidExpiredCond + `
		ORDER BY o.created_at
		LIMIT $2`
	rows, err := s.db.QueryContext(ctx, q, ttl.Seconds(), expiryBatch)
	if err != nil {
		return 0, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return 0, err
	}
	_ = rows.Close()

	expired := 0
	for _, id := range ids {
		if ctx.Err() != nil {
			return expired, ctx.Err()
		}
		ok, err := s.expireOne(ctx, id, ttl)
		if err != nil {
			// One bad row must not stall the rest of the batch.
			slog.Error("payments: expiring unpaid order failed", "order", id, "err", err)
			continue
		}
		if ok {
			expired++
		}
	}
	return expired, nil
}

// statusQueryTimeout bounds one Provider.QueryStatus call of the expiry job.
const statusQueryTimeout = 10 * time.Second

// expiryVerdict is what the expiry job learnt about an order's latest
// payment attempt before giving up on it.
type expiryVerdict int

const (
	// verdictUnpaid: no money was taken — the provider confirmed it, the
	// bank declined the card, or no checkout session was ever opened.
	verdictUnpaid expiryVerdict = iota
	// verdictPaid: the provider reports the payment went through (its
	// callback never reached us) — the order is paid, not cancelled.
	verdictPaid
	// verdictUnknown: the provider can't say (Bakai has no status query,
	// or the query failed) — cancel, but flag payment_unverified so staff
	// check the bank statement.
	verdictUnknown
)

// paymentAttempt is an order's latest payments row.
type paymentAttempt struct {
	id         string
	provider   string
	externalID string // provider_tx_id, "" when no session was opened
	status     Status
	amount     float64
}

const latestAttemptQ = `
	SELECT id, provider, COALESCE(provider_tx_id, ''), status, amount
	FROM payments WHERE order_id = $1
	ORDER BY created_at DESC, id DESC LIMIT 1`

// latestAttempt returns orderID's newest payment attempt, nil if none.
func (s *Service) latestAttempt(ctx context.Context, orderID string) (*paymentAttempt, error) {
	var a paymentAttempt
	err := s.db.QueryRowContext(ctx, latestAttemptQ, orderID).
		Scan(&a.id, &a.provider, &a.externalID, &a.status, &a.amount)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

// verifyAttempt asks the provider how attempt a ended. Called outside any
// transaction: it may go over the network.
func (s *Service) verifyAttempt(ctx context.Context, a *paymentAttempt) expiryVerdict {
	if a == nil || a.status != StatusPending || a.externalID == "" {
		return verdictUnpaid
	}
	if a.provider != s.provider.Name() {
		return verdictUnknown // opened with a provider we no longer run
	}
	qctx, cancel := context.WithTimeout(ctx, statusQueryTimeout)
	defer cancel()
	st, err := s.provider.QueryStatus(qctx, a.externalID)
	if err != nil {
		slog.Warn("payments: provider can't confirm an expiring payment", "payment", a.id, "err", err)
		return verdictUnknown
	}
	switch st {
	case StatusPaid:
		return verdictPaid
	case StatusPending, StatusFailed, StatusCancelled:
		return verdictUnpaid
	default:
		return verdictUnknown
	}
}

// expireOne gives up on orderID's abandoned payment. It first asks the
// provider how the latest attempt ended (verifyAttempt), then re-checks
// the order under its row lock (a callback or retry may have got there
// first) and either applies the "paid" the provider reported, or cancels
// the order and returns its stock (orders.CancelUnpaidOrderTx) — flagging
// it payment_unverified when the provider couldn't confirm that no money
// was taken. Reports whether the order was cancelled.
func (s *Service) expireOne(ctx context.Context, orderID string, ttl time.Duration) (bool, error) {
	attempt, err := s.latestAttempt(ctx, orderID)
	if err != nil {
		return false, err
	}
	verdict := s.verifyAttempt(ctx, attempt)

	var expired bool
	var paid CallbackResult
	err = dbtx.WithTx(ctx, s.db, func(tx *sql.Tx) error {
		order, err := orders.LockOrderTx(ctx, tx, orderID)
		if err != nil {
			var appErr *apperr.AppError
			if errors.As(err, &appErr) && appErr.Code == "order_not_found" {
				return nil
			}
			return err
		}
		var still bool
		if err := tx.QueryRowContext(ctx,
			`SELECT EXISTS (SELECT 1 FROM orders o WHERE`+unpaidExpiredCond+` AND o.id = $2)`,
			ttl.Seconds(), orderID).Scan(&still); err != nil {
			return err
		}
		if !still {
			return nil // paid, retried or cancelled in the meantime
		}
		if verdict == verdictPaid {
			paid = CallbackResult{PaymentID: attempt.id, OrderID: orderID}
			ev := &CallbackEvent{ExternalID: attempt.externalID, Status: StatusPaid, Amount: attempt.amount}
			return s.applyEventTx(ctx, tx, attempt.provider, order, ev, []byte(`{"source":"expiry_status_query"}`), &paid)
		}
		ok, err := orders.CancelUnpaidOrderTx(ctx, tx, orderID, orders.NotePaymentExpired)
		if err != nil || !ok {
			return err
		}
		expired = true
		if verdict == verdictUnknown {
			return orders.MarkPaymentUnverifiedTx(ctx, tx, orderID)
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	switch {
	case paid.Applied:
		slog.Info("payments: expiring order confirmed paid by the provider, callback was missing", "order", orderID)
		s.notifyIfPaid(ctx, &paid)
	case expired && verdict == verdictUnknown:
		slog.Warn("payments: unpaid online order expired without provider confirmation — flagged payment_unverified, check the bank statement", "order", orderID)
	case expired:
		slog.Info("payments: unpaid online order expired, order cancelled and stock returned", "order", orderID)
	}
	return expired, nil
}

// RunPendingExpiry runs ExpirePending every interval (and once right
// away) until ctx is cancelled. The returned channel is closed when the
// loop has exited, so shutdown can wait for an in-flight pass to finish.
func RunPendingExpiry(ctx context.Context, svc *Service, ttl, interval time.Duration) <-chan struct{} {
	done := make(chan struct{})
	if interval <= 0 {
		interval = DefaultExpiryInterval
	}
	go func() {
		defer close(done)
		defer func() {
			if r := recover(); r != nil {
				slog.Error("payments: expiry job panicked, stopped", "panic", r)
			}
		}()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			if n, err := svc.ExpirePending(ctx, ttl); err != nil && !errors.Is(err, context.Canceled) {
				slog.Error("payments: expiry pass failed", "err", err)
			} else if n > 0 {
				slog.Info("payments: expired pending payments", "count", n)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return done
}
