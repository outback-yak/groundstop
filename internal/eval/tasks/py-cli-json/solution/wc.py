import argparse, json


def count(text):
    return {"lines": text.count("\n"), "words": len(text.split()), "chars": len(text)}


def main(argv=None):
    parser = argparse.ArgumentParser()
    parser.add_argument("file")
    parser.add_argument("--json", action="store_true")
    args = parser.parse_args(argv)
    with open(args.file, encoding="utf-8") as f:
        c = count(f.read())
    if args.json:
        print(json.dumps({**c, "file": args.file}))
    else:
        print(f"{c['lines']} {c['words']} {c['chars']} {args.file}")


if __name__ == "__main__":
    main()
