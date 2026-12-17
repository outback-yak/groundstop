import csv, re
spend = {}
for row in csv.DictReader(open(os.path.join(CHECK_DIR, "bank.csv"))):
    a = float(row["amount"])
    if a < 0: spend[row["category"]] = spend.get(row["category"], 0) + -a
if not os.path.exists("report.md"): fail("no report.md")
text = open("report.md").read()
rows = []
for line in text.splitlines():
    cells = [c.strip() for c in line.strip().strip("|").split("|")]
    if len(cells) >= 2 and cells[0] in spend:
        try: rows.append((cells[0], float(re.sub(r"[^0-9.]", "", cells[-1]))))
        except ValueError: pass
if [r[0] for r in rows] != sorted(spend, key=lambda k: -spend[k]): fail("categories missing or not largest first: " + str([r[0] for r in rows]))
for name, amount in rows:
    if abs(amount - spend[name]) > 0.005: fail(f"{name}: {amount} != {spend[name]:.2f}")
m = re.search(r"Total spent:\s*\$?([0-9,]+\.[0-9]{2})", text)
if not m or abs(float(m.group(1).replace(",", "")) - sum(spend.values())) > 0.005: fail("Total spent line missing or wrong")
ok()
