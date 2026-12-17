git log --format=%H --grep='^tidy calc$' > culprit.txt && python3 - <<'PY'
s = open('calc.py').read()
i, j = s.index('def add'), s.index('def sub')
open('calc.py', 'w').write(s[:i] + s[i:j].replace('a * b', 'a + b') + s[j:])
PY
