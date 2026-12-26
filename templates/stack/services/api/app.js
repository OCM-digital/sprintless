// The API: what the app and the admin ask. Every address starts with /api,
// and every shape it reads or answers is in packages/contract.
import { createServer } from "node:http";
import { Refused, newNote, note } from "../../packages/contract/index.js";

const UUID = /^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/;

// createApi returns the API as a server that is not listening yet, on the
// database behind pool.
export function createApi(pool) {
  const routes = {
    // Whether the API is up and reaches its database.
    "GET /api/health": async () => {
      await pool.query("select 1");
      return [200, { ok: true }];
    },

    // The newest notes first.
    "GET /api/notes": async () => {
      const { rows } = await pool.query("select * from note order by created_at desc, id limit 100");
      return [200, rows.map(note)];
    },

    // Adds a note, and leaves its words for the worker to count.
    "POST /api/notes": async (sent) => {
      const { text } = newNote(sent);
      const db = await pool.connect();
      try {
        await db.query("begin");
        const { rows } = await db.query("insert into note (text) values ($1) returning *", [text]);
        await db.query("insert into job (note_id) values ($1)", [rows[0].id]);
        await db.query("commit");
        return [201, note(rows[0])];
      } catch (error) {
        await db.query("rollback");
        throw error;
      } finally {
        db.release();
      }
    },

    // Takes a note away. The admin does this.
    "DELETE /api/notes/:id": async (_sent, id) => {
      if (!UUID.test(id)) return [404, { error: "There is no such note." }];
      const { rowCount } = await pool.query("delete from note where id = $1", [id]);
      return rowCount ? [204] : [404, { error: "There is no such note." }];
    },
  };

  return createServer(async (req, res) => {
    const answer = (status, body) => {
      res.writeHead(status, { "Content-Type": "application/json", "Cache-Control": "no-store" });
      res.end(body === undefined ? "" : JSON.stringify(body));
    };
    try {
      const { pathname } = new URL(req.url, "http://localhost");
      // The last part of an address under /api/notes/ is a note's id.
      const one = pathname.match(/^\/api\/notes\/([^/]+)$/);
      const handler = routes[`${req.method} ${one ? "/api/notes/:id" : pathname}`];
      if (!handler) return answer(404, { error: "The API has nothing at this address." });
      const sent = req.method === "POST" ? await read(req) : undefined;
      answer(...(await handler(sent, one?.[1])));
    } catch (error) {
      if (error instanceof Refused) return answer(400, { error: error.message });
      console.error(error);
      answer(500, { error: "Something went wrong in the API." });
    }
  });
}

// read returns what was sent, as JSON. Anything else is refused.
async function read(req) {
  let text = "";
  for await (const part of req) {
    text += part;
    if (text.length > 100_000) throw new Refused("That is too much to send.");
  }
  try {
    return JSON.parse(text);
  } catch {
    throw new Refused("The API reads JSON.");
  }
}
