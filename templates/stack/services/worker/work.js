// What the worker does with one job: counts the words of its note.
import { countWords } from "../../packages/contract/index.js";

// workOnce takes the oldest job nobody has, does it, and says whether there
// was one. Two workers never take the same job: the one that has it holds
// its row until it is done, and the other skips it.
export async function workOnce(pool) {
  const db = await pool.connect();
  try {
    await db.query("begin");
    const { rows } = await db.query(
      `select job.id, note.id as note_id, note.text
         from job join note on note.id = job.note_id
        where job.done_at is null
        order by job.id
        limit 1
        for update of job skip locked`,
    );
    if (rows.length === 0) {
      await db.query("rollback");
      return false;
    }
    await db.query("update note set words = $1 where id = $2", [countWords(rows[0].text), rows[0].note_id]);
    await db.query("update job set done_at = now() where id = $1", [rows[0].id]);
    await db.query("commit");
    return true;
  } catch (error) {
    await db.query("rollback");
    throw error;
  } finally {
    db.release();
  }
}
