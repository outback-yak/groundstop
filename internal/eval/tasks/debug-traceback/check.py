from orders import summarise
items = [{"price": 10.0, "qty": 2}, {"price": 5.5, "qty": 1}]
if summarise({"id": "A1", "items": items}) != "A1: 25.50": fail("plain order wrong")
if summarise({"id": "A2", "items": items, "coupon": {"percent": 10}}) != "A2: 22.95": fail("coupon order changed")
if summarise({"id": "A3", "items": items, "coupon": None}) != "A3: 25.50": fail("coupon None should mean no discount")
ok()
