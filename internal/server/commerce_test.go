package server

import (
	"testing"
	"time"
)

func TestPromoDiscount(t *testing.T) {
	for _, tc := range []struct {
		subtotal int64
		want     int64
		fail     bool
	}{
		{130000, 13000, false},
		{99000, 9900, false},
		{300000, 20000, false},
		{49999, 0, true},
	} {
		got, err := promoDiscount(tc.subtotal, 10, 50000, 20000)
		if got != tc.want || (err != nil) != tc.fail {
			t.Fatalf("subtotal %d: discount %d, error %v", tc.subtotal, got, err)
		}
	}
}

func TestDiscountedSnapPayload(t *testing.T) {
	p := discountedSnapPayload("ORD-1", 99000, 9900, "Customer", "", "", "", []orderItem{{ID: "KPI-MONTH", Name: "KPI", Price: 99000, Quantity: 1}})
	if p["transaction_details"].(map[string]any)["gross_amount"] != int64(89100) {
		t.Fatal("incorrect gross amount")
	}
	var total int64
	for _, item := range p["item_details"].([]orderItem) {
		total += item.Price * item.Quantity
	}
	if total != 89100 {
		t.Fatalf("incorrect total: %d", total)
	}
}

func TestSubscriptionState(t *testing.T) {
	paid := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if got := subscriptionState(kpiPlan, "pending", 30, nil, paid); got.Status != "pending" {
		t.Fatal(got)
	}
	if got := subscriptionState(kpiPlan, "paid", 30, &paid, paid.Add(time.Hour)); got.Status != "active" {
		t.Fatal(got)
	}
	if got := subscriptionState(kpiPlan, "paid", 30, &paid, paid.Add(30*24*time.Hour)); got.Status != "expired" {
		t.Fatal(got)
	}
	if got := subscriptionState(kpiPlan, "refunded", 30, &paid, paid); got.Status != "inactive" {
		t.Fatal(got)
	}
}

func TestSubscriptionRejectsChangedPrice(t *testing.T) {
	req := validCreateOrderRequest()
	req.SubscriptionPlan = kpiPlan
	req.Amount = 1000
	req.Items = []orderItem{{ID: "KPI-MONTH", Name: "KPI", Price: 1000, Quantity: 1}}
	if err := req.validate(); err == nil {
		t.Fatal("modified subscription price accepted")
	}
	req.Amount = kpiPrice
	req.Items[0].Price = kpiPrice
	if err := req.validate(); err != nil {
		t.Fatal(err)
	}
}
