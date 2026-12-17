def page(items, number, size=10):
    """Return page `number` (1-based) of `items`, `size` items per page."""
    start = number * size
    return items[start:start + size]


def page_count(items, size=10):
    """How many pages `items` fill, counting a final partial page."""
    return len(items) // size
