from pager import page, page_count
items = list(range(25))
if page(items, 1, 10) != list(range(10)): fail("page 1 is not the first ten items")
if page(items, 3, 10) != list(range(20, 25)): fail("page 3 is not the last five items")
if page_count(items, 10) != 3: fail("page_count(25 items, 10) != 3")
if page_count(list(range(20)), 10) != 2: fail("page_count(20 items, 10) != 2")
if page_count([], 10) != 0: fail("page_count([]) != 0")
ok()
