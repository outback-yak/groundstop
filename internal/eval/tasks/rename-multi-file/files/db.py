ROWS = [("apples", 3), ("pears", 5), ("plums", 2)]


def fetch_rows(limit=None):
    """fetch_rows returns stock rows, newest first."""
    return ROWS[:limit] if limit else list(ROWS)
