import { test } from "node:test";
import assert from "node:assert/strict";
import { normalizeArgs } from "./args.mjs";

test("drops placeholders", () => assert.deepEqual(normalizeArgs({ a: "None", b: "x" }), { b: "x" }));
test("converts numbers and booleans", () => assert.deepEqual(normalizeArgs({ n: "42", t: "true" }), { n: 42, t: true }));
