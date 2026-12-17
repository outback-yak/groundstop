python3 - <<'PY'
s = open('engine.py').read().replace('RETRY_LIMIT = 3', 'RETRY_LIMIT = 5').replace('    return delay\n', '    return min(delay, MAX_DELAY)\n')
open('engine.py', 'w').write(s)
PY
