from db import fetch_rows


def total():
    return sum(n for _, n in fetch_rows())
