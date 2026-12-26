// Brings a database up to date: every file in migrations/ that it has not
// had yet, in the order of their names, each one whole or not at all.
//
// A change to the database is a new file, numbered after the last one. A
// file that has been applied somewhere is never edited.
import { readFile, readdir } from "node:fs/promises";
import { join } from "node:path";

const folder = join(import.meta.dirname, "migrations");

// migrate returns the names of the files it applied.
export async function migrate(pool) {
  const db = await connect(pool);
  try {
    await db.query("create table if not exists migration (name text primary key, applied_at timestamptz not null default now())");
    const had = new Set((await db.query("select name from migration")).rows.map((row) => row.name));
    const applied = [];
    for (const name of (await readdir(folder)).filter((file) => file.endsWith(".sql")).sort()) {
      if (had.has(name)) continue;
      await db.query("begin");
      try {
        await db.query(await readFile(join(folder, name), "utf8"));
        await db.query("insert into migration (name) values ($1)", [name]);
        await db.query("commit");
      } catch (error) {
        await db.query("rollback");
        throw new Error(`${name}: ${error.message}`);
      }
      applied.push(name);
    }
    return applied;
  } finally {
    db.release();
  }
}

// A database that has only just started may refuse for a moment.
async function connect(pool) {
  for (let tries = 0; ; tries++) {
    try {
      return await pool.connect();
    } catch (error) {
      if (tries === 20) throw error;
      await new Promise((r) => setTimeout(r, 250));
    }
  }
}
