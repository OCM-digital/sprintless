import assert from "node:assert/strict";
import { test } from "node:test";
import { route } from "./door.js";
import { setName } from "./services.js";

test("the API keeps its addresses", () => {
  assert.deepEqual(route("/api/notes"), { to: "api", path: "/api/notes" });
  assert.deepEqual(route("/api/notes?limit=5"), { to: "api", path: "/api/notes?limit=5" });
});

test("the admin is under /admin and does not know it", () => {
  assert.deepEqual(route("/admin"), { redirect: "/admin/" });
  assert.deepEqual(route("/admin/"), { to: "admin", path: "/" });
  assert.deepEqual(route("/admin/style.css"), { to: "admin", path: "/style.css" });
});

test("everything else is the app", () => {
  assert.deepEqual(route("/"), { to: "web", path: "/" });
  assert.deepEqual(route("/about"), { to: "web", path: "/about" });
  // Not the API or the admin, only named like them.
  assert.deepEqual(route("/apiary"), { to: "web", path: "/apiary" });
  assert.deepEqual(route("/administration"), { to: "web", path: "/administration" });
});

test("two folders never share their containers", () => {
  assert.notEqual(setName("/home/ada/shop"), setName("/tmp/copy/shop"));
  assert.notEqual(setName("/home/ada/shop"), setName("/home/ada/shop", "test"));
  // What Docker takes as a name: small letters, digits and dashes.
  assert.match(setName("/home/ada/My Shop (2)"), /^[a-z0-9][a-z0-9-]*$/);
});
