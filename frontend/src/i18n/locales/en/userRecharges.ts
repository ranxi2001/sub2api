export default {
  "title": "User recharge records",
  "autoRefresh": "Auto-refresh · 5s",
  "refresh": "Refresh",
  "description": "Paid orders and credited transactions. Order amounts and credited balances are labelled separately. Refunds retain the original record and current status; payment-linked credits are not counted twice.",
  "account": "User account",
  "search": "Email, username or user ID",
  "source": "Source",
  "method": "Payment method",
  "allSources": "All sources",
  "allMethods": "All methods",
  "period": "Period",
  "allTime": "All history",
  "last30": "Last 30 days",
  "last7": "Last 7 days",
  "query": "Search",
  "updated": "Updated: {time}",
  "historyPage": "History pages keep a fixed query time. Return to page one for automatic updates.",
  "loading": "Updating…",
  "failed": "Update failed. The last result is retained. Retry or narrow the time range.",
  "legacyCards": "{count} historical automatic card orders lack redemption links. Their retained credits appear under Manual card / redemption; orders are not added a second time. Unknown payment methods are not inferred.",
  "amount": "Recharge amount",
  "currency": "Currency",
  "time": "Recharge time",
  "status": "Status",
  "unknown": "Not recorded",
  "deletedUser": "Deleted or unknown user #{id}",
  "refund": "Refunded {amount} {currency} (order currency)",
  "empty": "No recharge records in this range.",
  "pagination": "Page {page} · {total} records",
  "sources": {
    "payment": "Online payment",
    "card_auto": "Automatic card shop",
    "redeem": "Manual card / redemption",
    "admin": "Admin credit"
  },
  "kinds": {
    "balance": "Balance recharge",
    "subscription": "Subscription purchase"
  },
  "bases": {
    "paid": "Paid amount",
    "order_amount": "Payment order amount",
    "credited": "Credited balance, not payment"
  },
  "methods": {
    "binance_pay": "Binance UID transfer",
    "okx_pay": "OKX UID transfer",
    "bepusdt": "BEpusdt cryptocurrency",
    "easypay": "EasyPay",
    "alipay": "Alipay",
    "wxpay": "WeChat Pay",
    "stripe": "Stripe",
    "airwallex": "Airwallex",
    "unknown": "Not recorded"
  },
  "states": {
    "PAID": "Paid, awaiting credit",
    "RECHARGING": "Crediting",
    "COMPLETED": "Completed",
    "FAILED": "Processing failed after payment",
    "REFUND_REQUESTED": "Refund requested",
    "REFUNDING": "Refunding",
    "REFUND_PENDING": "Refund pending",
    "PARTIALLY_REFUNDED": "Partially refunded",
    "REFUNDED": "Refunded",
    "REFUND_FAILED": "Refund failed"
  }
}
