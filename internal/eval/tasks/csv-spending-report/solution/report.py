import csv
spend = {}
for row in csv.DictReader(open("bank.csv")):
    a = float(row["amount"])
    if a < 0:
        spend[row["category"]] = spend.get(row["category"], 0) - a
lines = ["| Category | Spent |", "|---|---|"]
for k in sorted(spend, key=lambda k: -spend[k]):
    lines.append(f"| {k} | {spend[k]:.2f} |")
lines.append("")
lines.append(f"Total spent: {sum(spend.values()):.2f}")
open("report.md", "w").write("\n".join(lines) + "\n")
