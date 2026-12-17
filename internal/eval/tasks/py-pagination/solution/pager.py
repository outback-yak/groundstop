def page(items, number, size=10):
    start = (number - 1) * size
    return items[start:start + size]


def page_count(items, size=10):
    return -(-len(items) // size)
