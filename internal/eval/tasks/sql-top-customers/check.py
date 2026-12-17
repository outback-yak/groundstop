import sqlite3
q = open("top_customers.sql").read() if os.path.exists("top_customers.sql") else fail("no top_customers.sql")
hidden = sqlite3.connect(":memory:")
hidden.executescript("create table customers(id integer primary key, name text); create table orders(id integer primary key, customer_id integer, ordered_on text, amount real);")
hidden.executemany("insert into customers values (?, ?)", [(1, "Ira"), (2, "Jas"), (3, "Kai"), (4, "Lu"), (5, "Mo")])
hidden.executemany("insert into orders values (?, ?, ?, ?)", [(1, 1, "2025-03-01", 50), (2, 1, "2025-04-01", 60), (3, 2, "2025-12-31", 200), (4, 3, "2026-01-01", 900), (5, 3, "2025-01-01", 5), (6, 4, "2024-12-31", 700), (7, 4, "2025-06-06", 100), (8, 5, "2025-02-02", 30)])
try: rows = hidden.execute(q.strip().rstrip(";")).fetchall()
except Exception as e: fail("query fails: " + str(e))
want = [("Jas", 200.0), ("Ira", 110.0), ("Lu", 100.0)]
if [(r[0], float(r[1])) for r in rows] != want: fail("got " + str(rows))
ok()
