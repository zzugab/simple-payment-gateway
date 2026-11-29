# Native Midtrans lab (local only)

Use a fresh Sandbox server key, APP_ENV=development, and Docker Compose's localhost port. Never use real card or customer data.

- Configure voucher campaigns in Midtrans Promo Management, not the application.
- Catering and Custom: one-time Snap payments.
- KPI Monthly: consent, initial card payment of IDR 99,000 before eligible provider promo, and up to 12 subsequent monthly charges of IDR 99,000. Snap displays the first scheduled date. One Click/card tokenization must be enabled by Midtrans.
- After initial payment, the backend registers the subscription automatically on verified payment refresh or webhook. The checkout polls every five seconds for up to 15 minutes while the order is open, and checks when focus returns. Manual Check status is a fallback. The backend uses the authenticated Status API's saved token; if absent, activation remains blocked. Never submit a card token manually.
- The checkout exposes subscription controls after verification and only shows Disable for a confirmed active subscription. A unique order reservation prevents duplicate registration from webhook and polling; uncertain outcomes require manual reconciliation rather than another create request.
- Native promo evidence requires promo_details.original_amount and code from the authenticated provider response. If absent, mismatched amounts fail closed. The order amount is the original price; payment amount is the verified charged price.
- Migration 000004 is retained for existing local databases; its internal promo features are no longer exposed. Migration 000005 adds native fields. Old pending internally discounted orders are not payable in this version; create fresh Sandbox orders.
- No auth, recurring-payment webhook processing or automatic reconciliation yet. Do not publish this lab or deploy to staging.

## Subscription details panel

After verified payment and registration, the checkout fetches GET /api/v1/orders/{orderNumber}/subscription automatically. The endpoint allowlists safe fields from Midtrans Get Subscription and adds the original payment record from PostgreSQL. The panel shows provider status, amount, schedule (WIB), billing cycle when present, and successful recurring transaction IDs. Missing data is shown as unavailable; individual recurring amounts and timestamps are not inferred. The next scheduled charge is not shown as a completed payment. Disable is only shown after a successful active-status check. Refresh is a read operation; it does not register or charge a subscription. No card tokens, raw provider JSON or customer details are returned.

## Native voucher input

Create and activate a voucher campaign in Midtrans Sandbox Promo Management. The optional checkout promo field is saved as orders.metadata.requested_promo_code and sent to Snap as custom_field1. This is not automatic redemption or a promo validation API. Customers copy and re-enter the voucher on the hosted Snap page, where Midtrans applies eligibility and discounts. If desired, enable "Allow redemptions if matches custom fields" on the campaign to require a matching custom field. The original order amount stays unchanged; only verified provider promo evidence can change the recorded payment amount. No internal promo table lookup, new migration or local discount is used. Use a fresh order if changing a previously issued Snap transaction's voucher.

References: https://docs.midtrans.com/docs/promo-management and https://docs.midtrans.com/reference/request-body-json-parameter.
