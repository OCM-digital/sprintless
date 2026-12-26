// The API and the worker against a real database. The tests start the
// containers they need themselves, a set apart from `make up`'s, and make a
// database of their own in it, so every run starts from nothing.
import assert from "node:assert/strict";
import { randomBytes } from "node:crypto";
import { after, before, test } from "node:test";
import pg from "pg";
import { startServices } from "../../run/services.js";
import { workOnce } from "../worker/work.js";
import { createApi } from "./app.js";
import { migrate } from "./migrate.js";

let services, pool, api, address;
const name = `test_${randomBytes(6).toString("hex")}`;

// The address of another database beside the one that was given.
const beside = (url, database) => Object.assign(new URL(url), { pathname: `/${database}` }).href;

// one runs a single statement on the database the containers come with.
async function one(statement) {
  const client = new pg.Client({ connectionString: services.databaseUrl });
  await client.connect();
  try {
    await client.query(statement);
  } finally {
    await client.end();
  }
}

before(async () => {
  services = await startServices({ kind: "test", quiet: true });
  await one(`create database ${name}`);
  pool = new pg.Pool({ connectionString: beside(services.databaseUrl, name) });
  await migrate(pool);
  api = createApi(pool);
  await new Promise((resolve) => api.listen(0, "127.0.0.1", resolve));
  address = `http://127.0.0.1:${api.address().port}`;
});

after(async () => {
  await new Promise((resolve) => api.close(resolve));
  await pool.end();
  await one(`drop database ${name}`);
  services.stop();
});

const send = (method, path, body) =>
  fetch(address + path, { method, headers: { "Content-Type": "application/json" }, body: body === undefined ? undefined : JSON.stringify(body) });

test("the API is up and reaches its database", async () => {
  const answer = await send("GET", "/api/health");
  assert.equal(answer.status, 200);
  assert.deepEqual(await answer.json(), { ok: true });
});

test("a database that is up to date is left as it is", async () => {
  assert.deepEqual(await migrate(pool), []);
});

test("a note is added, listed, counted by the worker and removed", async () => {
  const added = await send("POST", "/api/notes", { text: " Buy milk and bread " });
  assert.equal(added.status, 201);
  const note = await added.json();
  assert.equal(note.text, "Buy milk and bread");
  assert.equal(note.words, null);

  // The worker has one job, does it, and then has none.
  assert.equal(await workOnce(pool), true);
  assert.equal(await workOnce(pool), false);

  const listed = await (await send("GET", "/api/notes")).json();
  assert.equal(listed.find((each) => each.id === note.id).words, 4);

  assert.equal((await send("DELETE", `/api/notes/${note.id}`)).status, 204);
  assert.equal((await send("DELETE", `/api/notes/${note.id}`)).status, 404);
  const left = await (await send("GET", "/api/notes")).json();
  assert.equal(left.some((each) => each.id === note.id), false);
});

test("what is not a note is refused, and says why", async () => {
  const answer = await send("POST", "/api/notes", { text: "   " });
  assert.equal(answer.status, 400);
  assert.deepEqual(await answer.json(), { error: "A note needs some words." });
  assert.equal((await fetch(`${address}/api/notes`, { method: "POST", body: "not JSON" })).status, 400);
});

test("an address the API does not have is a 404, not an error", async () => {
  assert.equal((await send("GET", "/api/nothing")).status, 404);
  assert.equal((await send("DELETE", "/api/notes/not-an-id")).status, 404);
});
