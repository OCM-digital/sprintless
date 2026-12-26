// The app: the pages in site/, as people see them. It asks the API for
// everything it shows, at /api of its own address.
import { join } from "node:path";
import { serveFolder } from "../../packages/static/index.js";

serveFolder(join(import.meta.dirname, "site"), Number(process.env.PORT), "app");
