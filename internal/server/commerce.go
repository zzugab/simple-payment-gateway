package server

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const kpiPlan = "KPI-30D"
const kpiPrice int64 = 99000
const kpiDays = 30

var errInvalidPromo = errors.New("promo is unavailable or minimum subtotal is not met")

func validateSubscription(req *createOrderRequest) error {
	if req.SubscriptionPlan == "" {
		return nil
	}
	if req.SubscriptionPlan != kpiPlan || req.Amount != kpiPrice ||
		len(req.Items) != 1 || req.Items[0].ID != "KPI-MONTH" ||
		req.Items[0].Price != kpiPrice || req.Items[0].Quantity != 1 {
		return errors.New("KPI-30D requires exactly one KPI-MONTH item at 99000 IDR")
	}
	return nil
}

func promoDiscount(subtotal, percent, minimum, cap int64) (int64, error) {
	if subtotal < minimum || subtotal < 1 || subtotal > maxLabAmount || percent < 1 || percent > 99 || cap < 1 {
		return 0, errInvalidPromo
	}
	discount := subtotal * percent / 100
	if discount > cap {
		discount = cap
	}
	if discount < 1 || discount >= subtotal {
		return 0, errInvalidPromo
	}
	return discount, nil
}

type promoReader interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func loadDiscount(ctx context.Context, db promoReader, code string, subtotal int64) (int64, error) {
	if code == "" {
		return 0, nil
	}
	var percent, minimum, cap int64
	err := db.QueryRow(ctx, "SELECT percent_off,min_subtotal,max_discount FROM promo_codes WHERE code=$1 AND active", code).Scan(&percent, &minimum, &cap)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, errInvalidPromo
	}
	if err != nil {
		return 0, err
	}
	return promoDiscount(subtotal, percent, minimum, cap)
}

func normalizeCode(code string) string {
	return strings.ToUpper(strings.TrimSpace(code))
}

// Pricing is snapshotted at order creation; never accept a negative client item.
func discountedSnapPayload(number string, subtotal, discount int64, name, email, phone, description string, items []orderItem) map[string]any {
	payload := snapPayload(number, subtotal, name, email, phone, description, items)
	if discount > 0 {
		payload["transaction_details"].(map[string]any)["gross_amount"] = subtotal - discount
		lines := append([]orderItem(nil), payload["item_details"].([]orderItem)...)
		payload["item_details"] = append(lines, orderItem{ID: "PROMO-DISCOUNT", Name: "Promo discount", Price: -discount, Quantity: 1})
	}
	return payload
}

type subscriptionResponse struct {
	Plan      string     `json:"plan"`
	Status    string     `json:"status"`
	StartsAt  *time.Time `json:"startsAt,omitempty"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
}

func subscriptionState(plan, orderStatus string, days int, paidAt *time.Time, now time.Time) subscriptionResponse {
	result := subscriptionResponse{Plan: plan, Status: "pending"}
	if orderStatus == "refunded" || orderStatus == "partially_refunded" || orderStatus == "cancelled" || orderStatus == "expired" {
		result.Status = "inactive"
		return result
	}
	if orderStatus != "paid" || paidAt == nil {
		return result
	}
	expires := paidAt.Add(time.Duration(days) * 24 * time.Hour)
	result.StartsAt, result.ExpiresAt = paidAt, &expires
	result.Status = "active"
	if !now.Before(expires) {
		result.Status = "expired"
	}
	return result
}

func subscriptionHandler(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var plan, state string
		var days int
		var paidAt *time.Time
		err := pool.QueryRow(r.Context(), `
			SELECT o.subscription_plan, o.status, o.subscription_days,
			       (SELECT MIN(p.paid_at) FROM payments p WHERE p.order_id=o.id)
			FROM orders o
			WHERE o.order_number=$1 AND o.subscription_plan IS NOT NULL
		`, chi.URLParam(r, "orderNumber")).Scan(&plan, &state, &days, &paidAt)
		if errors.Is(err, pgx.ErrNoRows) {
			writeAPIError(w, 404, "subscription_not_found", "Subscription order was not found")
			return
		}
		if err != nil {
			writeAPIError(w, 500, "database_error", "Unable to read subscription")
			return
		}
		writeJSON(w, 200, subscriptionState(plan, state, days, paidAt, time.Now()))
	}
}

func promoQuoteHandler(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		code := normalizeCode(chi.URLParam(r, "code"))
		subtotal, err := strconv.ParseInt(r.URL.Query().Get("subtotal"), 10, 64)
		if err != nil || subtotal < 1 || subtotal > maxLabAmount || code == "" || len(code) > 32 {
			writeAPIError(w, 422, "validation_error", "Invalid promo code or subtotal")
			return
		}
		discount, err := loadDiscount(r.Context(), pool, code, subtotal)
		if errors.Is(err, errInvalidPromo) {
			writeAPIError(w, 422, "invalid_promo", err.Error())
			return
		}
		if err != nil {
			writeAPIError(w, 500, "database_error", "Unable to quote promo")
			return
		}
		writeJSON(w, 200, map[string]any{"promoCode": code, "subtotal": subtotal, "discountAmount": discount, "amount": subtotal - discount})
	}
}
