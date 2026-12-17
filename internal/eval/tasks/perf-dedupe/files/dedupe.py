def dedupe(items):
    """Items in their original order, each only once."""
    out = []
    for x in items:
        if x not in out:
            out.append(x)
    return out
