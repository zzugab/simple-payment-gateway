# Native Midtrans lab (local only)

Use a fresh Sandbox server key, APP_ENV=development, and Docker Compose's localhost port. Never use real card or customer data.

- Configure voucher campaigns in Midtrans Promo Management, not the application.
- Catering and Custom: one-time Snap payments.
- KPI Monthly: consent, initial card payment of IDR 99,000 before eligible provider promo, and up to 12 subsequent monthly charges of IDR 99,000. Snap displays the first scheduled date. One Click/card tokenization must be enabled by Midtrans.
- Refresh payment status, then select Activate subscription. The backend uses the authenticated Status API's saved token; if absent, activation is blocked. Never submit a card token manually.
- Check subscription or disable future billing with the provided buttons. The create endpoint reserves a local record before contacting Midtrans; uncertain outcomes require manual reconciliation.
- Native promo evidence requires promo_details.original_amount and code from the authenticated provider response. If absent, mismatched amounts fail closed. The order amount is the original price; payment amount is the verified charged price.
- Migration 000004 is retained for existing local databases; its internal promo features are no longer exposed. Migration 000005 adds native fields. Old pending internally discounted orders are not payable in this version; create fresh Sandbox orders.
- No auth, recurring-payment webhook processing or automatic reconciliation yet. Do not publish this lab or deploy to staging.
