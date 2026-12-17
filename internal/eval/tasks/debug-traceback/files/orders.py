def summarise(order):
    """One line about an order; a coupon takes a percentage off the subtotal."""
    subtotal = sum(item["price"] * item["qty"] for item in order["items"])
    discount = subtotal * order["coupon"]["percent"] / 100
    return f"{order['id']}: {subtotal - discount:.2f}"
