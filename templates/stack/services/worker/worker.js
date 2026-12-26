// The worker: does what the API leaves for later, so nobody waits for it.
// It looks for jobs twice a second, and does them one at a time.
import pg from "pg";
import { workOnce } from "./work.js";

const pool = new pg.Pool({ connectionString: process.env.DATABASE_URL });
console.log("The worker is looking for jobs");

for (;;) {
  try {
    while (await workOnce(pool));
  } catch (error) {
    // The database may be away for a moment. The job is still there after.
    console.error(error.message);
  }
  await new Promise((r) => setTimeout(r, 500));
}
