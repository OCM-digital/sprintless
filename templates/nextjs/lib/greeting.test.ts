import assert from "node:assert/strict";
import { test } from "node:test";

import { greeting } from "./greeting.ts";

test("greets by name", () => {
  assert.equal(greeting("Anna"), "Hello, Anna.");
});

test("greets without a name", () => {
  assert.equal(greeting(null), "Hello.");
  assert.equal(greeting("   "), "Hello.");
});
