// make seed: test data, so that the app has something to show where it has
// only just been set up, such as in a preview of a change.
//
// It can be run again: a note that is there is left alone. It starts the
// database itself when nothing has, and stops it again when it did.
import { existsSync } from "node:fs";
import pg from "pg";
import { migrate } from "../services/api/migrate.js";
import { startServices } from "./services.js";

if (existsSync(".env")) process.loadEnvFile(".env");

// What the test data is. Add to it as the app grows; an id is what tells a
// note that is there from one that is missing, so never change one.
const NOTES = [
  { id: "5eed0000-0000-4000-8000-000000000001", text: "Buy milk and bread" },
  { id: "5eed0000-0000-4000-8000-000000000002", text: "Call the plumber about the kitchen tap before Friday" },
  { id: "5eed0000-0000-4000-8000-000000000003", text: "Read the pipeline's gates through once more" },
];

let services;
try {
  services = await startServices({ quiet: true });
  const pool = new pg.Pool({ connectionString: services.databaseUrl });
  await migrate(pool);
  let added = 0;
  for (const note of NOTES) {
    const { rowCount } = await pool.query("insert into note (id, text) values ($1, $2) on conflict (id) do nothing", [note.id, note.text]);
    // Its words are left for the worker to count, as for any note.
    if (rowCount) await pool.query("insert into job (note_id) values ($1)", [note.id]);
    added += rowCount;
  }
  await pool.end();
  console.log(added ? `Added ${added} of ${NOTES.length} notes` : `The ${NOTES.length} notes are there already`);
} catch (error) {
  console.error(error.message);
  process.exitCode = 1;
} finally {
  services?.stopAndWait();
}
