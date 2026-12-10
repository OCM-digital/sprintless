// Builds what gets deployed: a copy of site/ in dist/site, ready for any web
// server. There is nothing to compile.
//
// BASE_PATH is set where the website is served under a path of another one,
// such as /podcast. The files are then put under that path, so they are found
// where the other website asks for them. The pages point at each other and at
// their files with relative addresses, so they work under any path.
import { cp, mkdir, rm } from "node:fs/promises";
import { join } from "node:path";

const base = (process.env.BASE_PATH ?? "").replace(/^\/+|\/+$/g, "");
const out = join("dist", "site");

await rm(out, { recursive: true, force: true });
await mkdir(join(out, base), { recursive: true });
await cp("site", join(out, base), { recursive: true });
console.log(`Built ${join(out, base)}`);
