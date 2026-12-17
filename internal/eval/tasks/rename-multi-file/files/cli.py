import db
import report


def main():
    for name, n in db.fetch_rows(2):
        print(name, n)
    print("total", report.total())


if __name__ == "__main__":
    main()
