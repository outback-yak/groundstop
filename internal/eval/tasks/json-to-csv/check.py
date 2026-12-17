import csv
rows = list(csv.reader(open("users.csv", newline="")))
want = [["id", "name", "email", "city"], ["1", "Ana Lima", "ana@example.com", "Porto"], ["2", "Lee, Jordan", "jordan@example.com", "Sydney"], ["3", "Sita Rai", "sita@example.com", "Pokhara"], ["4", "Kenji Mori", "", "Osaka"], ["5", 'Zoe "Z" Park', "zoe@example.com", "Seoul"]]
if rows != want: fail("users.csv rows differ: " + str(rows)[:300])
ok()
