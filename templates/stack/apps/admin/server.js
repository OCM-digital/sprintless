// The admin: the pages in site/, for the people who look after what is in
// the app. The door has it under /admin; here its addresses start at /.
import { join } from "node:path";
import { serveFolder } from "../../packages/static/index.js";

serveFolder(join(import.meta.dirname, "site"), Number(process.env.PORT), "admin");
