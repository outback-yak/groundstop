def summarise(order):
    subtotal = sum(item["price"] * item["qty"] for item in order["items"])
    coupon = order.get("coupon") or {}
    discount = subtotal * coupon.get("percent", 0) / 100
    return f"{order['id']}: {subtotal - discount:.2f}"
