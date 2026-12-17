import { test } from "node:test";
import assert from "node:assert/strict";
import { formatDay } from "./dates.mjs";

test("formats a day", () => assert.equal(formatDay(new Date("2026-03-07T12:00:00Z")), "2026-03-07"));
