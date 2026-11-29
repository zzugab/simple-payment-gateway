package server

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const monthlyPrice int64 = 99000
const monthlyCycles = 12

func nativeLabEnabled() bool {
	return os.Getenv("APP_ENV") == "development" && strings.HasPrefix(os.Getenv("MIDTRANS_SERVER_KEY"), "SB-Mid-server-")
}

func validateRecurring(req *createOrderRequest) error {
	if !req.Recurring {
		return nil
	}
	if !nativeLabEnabled() {
		return errors.New("recurring lab requires development and a Sandbox key")
	}
	if req.Amount != monthlyPrice || len(req.Items) != 1 ||
		req.Items[0].ID != "KPI-MONTH" || req.Items[0].Price != monthlyPrice || req.Items[0].Quantity != 1 {
		return errors.New("recurring requires one KPI-MONTH item at 99000 IDR")
	}
	return nil
}

func recurringSnap(payload map[string]any, start time.Time) {
	payload["enabled_payments"] = []string{"credit_card"}
	payload["credit_card"] = map[string]any{"secure": true, "save_card": true}
	payload["recurring"] = map[string]any{
		"required": true, "interval_unit": "month",
		"start_time": subscriptionTime(start),
	}
}

func subscriptionTime(t time.Time) string {
	return t.In(time.FixedZone("WIB", 7*3600)).Format("2006-01-02 15:04:05 -0700")
}

type nativePromo struct {
	OriginalAmount string `json:"original_amount"`
	Code           string `json:"code"`
}

// Never accept a smaller amount without authenticated provider promo evidence.
func verifiedPromoAmount(n midtransNotice, original, current int64, state string) (int64, string, bool) {
	amount, err := rupiah(n.GrossAmount)
	if err != nil || amount <= 0 || amount > original {
		return 0, "", false
	}
	if state != "pending" && state != "authorize" && amount != current {
		return 0, "", false
	}
	if amount == original {
		return amount, "", true
	}
	if n.Promo == nil || strings.TrimSpace(n.Promo.Code) == "" {
		return 0, "", false
	}
	before, err := rupiah(n.Promo.OriginalAmount)
	if err != nil || before != original {
		return 0, "", false
	}
	return amount, n.Promo.Code, true
}

type nativeSubscription struct {
	ID     string `json:"id,omitempty"`
	Status string `json:"status"`
}

// Only allowlisted fields from Midtrans are decoded and exposed to the lab UI.
// In particular, token, customer_details and metadata are intentionally omitted.
type subscriptionDetails struct {
	nativeSubscription
	Name           string                `json:"name,omitempty"`
	Amount         string                `json:"amount,omitempty"`
	Currency       string                `json:"currency,omitempty"`
	CreatedAt      string                `json:"created_at,omitempty"`
	PaymentType    string                `json:"payment_type,omitempty"`
	Schedule       *subscriptionSchedule `json:"schedule,omitempty"`
	TransactionIDs []string              `json:"transaction_ids,omitempty"`
	InitialPayment *initialPaymentDetail `json:"initial_payment,omitempty"`
	Verified       bool                  `json:"verified"`
}

type subscriptionSchedule struct {
	Interval            int    `json:"interval"`
	IntervalUnit        string `json:"interval_unit"`
	MaxInterval         *int   `json:"max_interval,omitempty"`
	CurrentInterval     *int   `json:"current_interval,omitempty"`
	StartTime           string `json:"start_time,omitempty"`
	PreviousExecutionAt string `json:"previous_execution_at,omitempty"`
	NextExecutionAt     string `json:"next_execution_at,omitempty"`
}

type initialPaymentDetail struct {
	Amount        int64      `json:"amount"`
	Currency      string     `json:"currency"`
	Status        string     `json:"status"`
	PaidAt        *time.Time `json:"paid_at,omitempty"`
	TransactionID string     `json:"transaction_id,omitempty"`
	PromoCode     string     `json:"promo_code,omitempty"`
}

// ensureNativeSubscription runs only after the initial payment was independently
// verified and committed. The unique order_id reservation prevents double
// registration even when a webhook and a browser refresh arrive concurrently.
func (s snapClient) ensureNativeSubscription(ctx context.Context, pool *pgxpool.Pool, n midtransNotice) *nativeSubscription {
	if !nativeLabEnabled() {
		return nil
	}
	var oid, state string
	var start *time.Time
	var recurring bool
	err := pool.QueryRow(ctx, "SELECT id,status,recurring_requested,recurring_start_at FROM orders WHERE order_number=$1", n.OrderID).Scan(&oid, &state, &recurring, &start)
	if err != nil {
		requestLogger(ctx).Warn("subscription_order_lookup_failed")
		return &nativeSubscription{Status: "verification_failed"}
	}
	if !recurring || state != "paid" {
		return nil
	}
	var existing nativeSubscription
	err = pool.QueryRow(ctx, "SELECT COALESCE(provider_subscription_id,''),status FROM midtrans_subscriptions WHERE order_id=$1", oid).Scan(&existing.ID, &existing.Status)
	if err == nil {
		return &existing
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return &nativeSubscription{Status: "verification_failed"}
	}
	if start == nil || !start.After(time.Now()) {
		return &nativeSubscription{Status: "schedule_expired"}
	}
	if !successfulSubscriptionPayment(n) || n.SavedToken == "" {
		requestLogger(ctx).Warn("subscription_token_unavailable", "order_number", n.OrderID)
		return &nativeSubscription{Status: "token_unavailable"}
	}
	if n.TokenExpiry != "" {
		expiry, parseErr := time.ParseInLocation("2006-01-02 15:04:05", n.TokenExpiry, time.FixedZone("WIB", 7*3600))
		if parseErr != nil || !expiry.After(*start) {
			return &nativeSubscription{Status: "token_expired"}
		}
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return &nativeSubscription{Status: "verification_failed"}
	}
	defer tx.Rollback(ctx)
	var currentState, transactionID string
	var original, paid int64
	err = tx.QueryRow(ctx, "SELECT o.status,o.amount,p.amount,COALESCE(p.provider_transaction_id,'') FROM payments p JOIN orders o ON p.order_id=o.id WHERE o.id=$1 AND p.provider='midtrans' AND p.provider_order_id=$2 FOR UPDATE OF p,o", oid, n.OrderID).Scan(&currentState, &original, &paid, &transactionID)
	amount, _, ok := verifiedPromoAmount(n, original, paid, "settlement")
	if err != nil || currentState != "paid" || original != monthlyPrice || !ok || amount != paid || transactionID != n.TransactionID {
		return &nativeSubscription{Status: "verification_failed"}
	}
	tag, err := tx.Exec(ctx, "INSERT INTO midtrans_subscriptions(order_id,status) VALUES($1,'uncertain') ON CONFLICT(order_id) DO NOTHING", oid)
	if err != nil || tx.Commit(ctx) != nil {
		return &nativeSubscription{Status: "verification_failed"}
	}
	if tag.RowsAffected() != 1 {
		// A concurrent request already reserved the order. Never send another POST.
		if err := pool.QueryRow(ctx, "SELECT COALESCE(provider_subscription_id,''),status FROM midtrans_subscriptions WHERE order_id=$1", oid).Scan(&existing.ID, &existing.Status); err == nil {
			return &existing
		}
		return &nativeSubscription{Status: "uncertain"}
	}
	body := map[string]any{
		"name":   "KPI-" + strings.TrimPrefix(n.OrderID, "ORD-"),
		"amount": strconv.FormatInt(monthlyPrice, 10), "currency": "IDR",
		"payment_type": "credit_card", "token": n.SavedToken,
		"schedule": map[string]any{"interval": 1, "interval_unit": "month", "max_interval": monthlyCycles, "start_time": subscriptionTime(*start)},
	}
	// Bound this second provider call; keep payment success independent of the
	// subscription result. A timeout can mean Midtrans accepted the request.
	providerCtx, cancelProvider := context.WithTimeout(ctx, 5*time.Second)
	defer cancelProvider()
	var result nativeSubscription
	err = s.request(providerCtx, "POST", "https://api.sandbox.midtrans.com/v1/subscriptions", body, &result)
	if err != nil || result.ID == "" || result.Status != "active" {
		requestLogger(ctx).Warn("subscription_creation_uncertain", "order_number", n.OrderID)
		return &nativeSubscription{Status: "uncertain"}
	}
	saveCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := pool.Exec(saveCtx, "UPDATE midtrans_subscriptions SET provider_subscription_id=$2,status='active' WHERE order_id=$1", oid, result.ID); err != nil {
		return &nativeSubscription{Status: "uncertain"}
	}
	return &result
}

func successfulSubscriptionPayment(n midtransNotice) bool {
	return n.TransactionID != "" && n.PaymentType == "credit_card" &&
		(n.Status == "settlement" || (n.Status == "capture" && n.Fraud == "accept"))
}

func (s snapClient) nativeSubscriptionStatus(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool) {
	w.Header().Set("Cache-Control", "no-store")
	if !nativeLabEnabled() {
		writeAPIError(w, 403, "lab_only", "Local Sandbox lab only")
		return
	}
	ctx := r.Context()
	number := chi.URLParam(r, "orderNumber")
	var result subscriptionDetails
	err := pool.QueryRow(ctx, "SELECT COALESCE(s.provider_subscription_id,''),s.status FROM midtrans_subscriptions s JOIN orders o ON o.id=s.order_id WHERE o.order_number=$1", number).Scan(&result.ID, &result.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		writeAPIError(w, 404, "subscription_not_found", "Subscription is not registered")
		return
	}
	if err != nil {
		writeAPIError(w, 500, "database_error", "Unable to read subscription")
		return
	}
	if result.ID != "" {
		var remote subscriptionDetails
		if err := s.request(ctx, "GET", "https://api.sandbox.midtrans.com/v1/subscriptions/"+url.PathEscape(result.ID), nil, &remote); err != nil || remote.ID != result.ID || (remote.Status != "active" && remote.Status != "inactive") {
			writeAPIError(w, 502, "provider_unverified", "Unable to verify subscription")
			return
		}
		result = remote
		result.Verified = true
	}
	var initial initialPaymentDetail
	err = pool.QueryRow(ctx, "SELECT p.amount,p.currency,p.status,p.paid_at,COALESCE(p.provider_transaction_id,''),COALESCE(p.promo_code,'') FROM payments p JOIN orders o ON o.id=p.order_id WHERE o.order_number=$1 AND p.provider='midtrans' ORDER BY p.created_at LIMIT 1", number).Scan(&initial.Amount, &initial.Currency, &initial.Status, &initial.PaidAt, &initial.TransactionID, &initial.PromoCode)
	if err == nil {
		result.InitialPayment = &initial
	} else if !errors.Is(err, pgx.ErrNoRows) {
		writeAPIError(w, 500, "database_error", "Unable to read initial payment")
		return
	}
	writeJSON(w, 200, result)
}

func (s snapClient) cancelNativeSubscription(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool) {
	if !nativeLabEnabled() {
		writeAPIError(w, 403, "lab_only", "Local Sandbox lab only")
		return
	}
	ctx := r.Context()
	var id string
	err := pool.QueryRow(ctx, "SELECT COALESCE(s.provider_subscription_id,'') FROM midtrans_subscriptions s JOIN orders o ON o.id=s.order_id WHERE o.order_number=$1", chi.URLParam(r, "orderNumber")).Scan(&id)
	if err != nil || id == "" {
		writeAPIError(w, 409, "subscription_unresolved", "No confirmed provider subscription ID")
		return
	}
	endpoint := "https://api.sandbox.midtrans.com/v1/subscriptions/" + url.PathEscape(id)
	var ack map[string]any
	var remote nativeSubscription
	if err := s.request(ctx, "POST", endpoint+"/disable", nil, &ack); err != nil {
		writeAPIError(w, 502, "cancel_uncertain", "Check subscription status in Midtrans")
		return
	}
	if err := s.request(ctx, "GET", endpoint, nil, &remote); err != nil || remote.ID != id || remote.Status != "inactive" {
		writeAPIError(w, 502, "cancel_uncertain", "Check subscription status in Midtrans")
		return
	}
	if _, err := pool.Exec(ctx, "UPDATE midtrans_subscriptions SET status='inactive' WHERE provider_subscription_id=$1", id); err != nil {
		writeAPIError(w, 500, "database_error", "Provider cancelled; local record not updated")
		return
	}
	writeJSON(w, 200, remote)
}
