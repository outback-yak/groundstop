python3 - <<'PY'
import sqlite3
db = sqlite3.connect("shop.db")
db.executescript("drop table if exists customers; drop table if exists orders; create table customers(id integer primary key, name text); create table orders(id integer primary key, customer_id integer, ordered_on text, amount real);")
db.executemany("insert into customers values (?, ?)", [[1,"Asha"],[2,"Bikram"],[3,"Chloe"],[4,"Dawa"],[5,"Elif"]])
db.executemany("insert into orders values (?, ?, ?, ?)", [[1,1,"2025-01-10",120],[2,2,"2025-02-11",300],[3,3,"2024-12-30",999],[4,1,"2025-05-01",250],[5,4,"2025-07-07",80],[6,5,"2025-08-08",410],[7,3,"2025-09-09",50],[8,2,"2026-01-02",700],[9,4,"2025-11-11",200]])
db.commit()
PY
