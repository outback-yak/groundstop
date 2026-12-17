set -e
git init -q -b main . 2>/dev/null || git init -q .
c() { git add -A && git -c user.name=Dev -c user.email=dev@example.com commit -q -m "$1"; }
printf 'def add(a, b):\n    return a + b\n\n\ndef sub(a, b):\n    return a - b\n' > calc.py; c "calc: add and sub"
printf '# calc\nSmall maths helpers.\n' > README.md; c "readme"
printf 'def add(a, b):\n    return a + b\n\n\ndef sub(a, b):\n    return a - b\n\n\ndef mul(a, b):\n    return a * b\n' > calc.py; c "calc: mul"
printf 'def add(a, b):\n    return a * b\n\n\ndef sub(a, b):\n    return a - b\n\n\ndef mul(a, b):\n    return a * b\n' > calc.py; c "tidy calc"
printf '# calc\nSmall maths helpers: add, sub, mul.\n' > README.md; c "readme: list functions"
printf 'from calc import mul\nprint(mul(6, 7))\n' > demo.py; c "demo script"
