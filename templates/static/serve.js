// Serves site/ on your machine, the way a web server would: a folder answers
// with its index.html, /about with about.html, and what is not there with
// 404.html. Nothing is kept in memory, so a file you save is there on the
// next reload.
import { createReadStream } from "node:fs";
import { stat } from "node:fs/promises";
import { createServer } from "node:http";
import { extname, join, normalize, resolve, sep } from "node:path";

const root = resolve("site");
const port = Number(process.env.PORT ?? 4780);

const TYPES = {
  ".html": "text/html; charset=utf-8",
  ".css": "text/css; charset=utf-8",
  ".js": "text/javascript; charset=utf-8",
  ".json": "application/json",
  ".svg": "image/svg+xml",
  ".png": "image/png",
  ".jpg": "image/jpeg",
  ".jpeg": "image/jpeg",
  ".webp": "image/webp",
  ".gif": "image/gif",
  ".ico": "image/x-icon",
  ".woff2": "font/woff2",
  ".txt": "text/plain; charset=utf-8",
  ".xml": "application/xml",
  ".pdf": "application/pdf",
};

const isFile = (path) => stat(path).then((s) => s.isFile(), () => false);

// find returns the file a path on the website stands for, if there is one.
async function find(path) {
  const at = normalize(join(root, path));
  // Never a file outside site/.
  if (at !== root && !at.startsWith(root + sep)) return null;
  for (const candidate of [at, join(at, "index.html"), `${at}.html`]) {
    if (await isFile(candidate)) return candidate;
  }
  return null;
}

createServer(async (req, res) => {
  let path;
  try {
    path = decodeURIComponent(new URL(req.url, "http://localhost").pathname);
  } catch {
    path = "/";
  }
  let file = await find(path);
  let status = 200;
  if (!file) {
    status = 404;
    file = await find("/404.html");
  }
  if (!file) {
    res.writeHead(404, { "Content-Type": "text/plain; charset=utf-8" }).end("Not found\n");
    return;
  }
  res.writeHead(status, { "Content-Type": TYPES[extname(file).toLowerCase()] ?? "application/octet-stream", "Cache-Control": "no-store" });
  createReadStream(file).pipe(res);
}).listen(port, () => console.log(`The website is on http://localhost:${port}`));
