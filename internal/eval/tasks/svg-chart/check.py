import xml.etree.ElementTree as ET
try: root = ET.parse("chart.svg").getroot()
except Exception as e: fail("chart.svg missing or not XML: " + str(e))
ns = lambda t: t.split("}")[-1]
def num(v):
    try: return float(str(v).replace("px", ""))
    except Exception: return None
rects = [e for e in root.iter() if ns(e.tag) == "rect" and num(e.get("height")) and num(e.get("x")) is not None]
texts = " ".join((e.text or "") for e in root.iter() if ns(e.tag) == "text")
values = [12, 30, 18, 42, 24, 6]
heights = sorted(set(num(r.get("height")) for r in rects))
bars = [r for r in rects if num(r.get("height")) < max(heights)] if len(rects) > 6 else rects
bars = sorted(bars, key=lambda r: num(r.get("x")))
if len(bars) < 6: fail(f"found {len(bars)} bars")
hs = [num(r.get("height")) for r in bars][:6]
scale = hs[3] / 42
if any(abs(h - v * scale) > 0.03 * hs[3] + 0.5 for h, v in zip(hs, values)): fail("bar heights are not proportional: " + str(hs))
missing = [m for m in ["Jan", "Feb", "Mar", "Apr", "May", "Jun"] if m not in texts]
if missing: fail("labels missing: " + str(missing))
ok()
