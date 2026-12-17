import argparse


def count(text):
    return {"lines": text.count("\n"), "words": len(text.split()), "chars": len(text)}


def main(argv=None):
    parser = argparse.ArgumentParser(description="Count lines, words and characters.")
    parser.add_argument("file")
    args = parser.parse_args(argv)
    with open(args.file, encoding="utf-8") as f:
        c = count(f.read())
    print(f"{c['lines']} {c['words']} {c['chars']} {args.file}")


if __name__ == "__main__":
    main()
