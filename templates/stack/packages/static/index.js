// Serves a folder of files the way a web server would: a folder answers with
// its index.html, /about with about.html, and what is not there with 404.
// Nothing is kept in memory, so a file you save is there on the next reload.
import { createReadStream } from "node:fs";
import { stat } from "node:fs/promises";
import { createServer } from "node:http";
import { extname, join, normalize, resolve, sep } from "node:path";

const TYPES = {
  ".html": "text/html; charset=utf-8",
  ".css": "text/css; charset=utf-8",
  ".js": "text/javascript; charset=utf-8",
  ".json": "application/json",
  ".svg": "image/svg+xml",
  ".png": "image/png",
  ".jpg": "image/jpeg",
  ".webp": "image/webp",
  ".ico": "image/x-icon",
  ".woff2": "font/woff2",
  ".txt": "text/plain; charset=utf-8",
};

const isFile = (path) => stat(path).then((s) => s.isFile(), () => false);

// serveFolder serves the files in folder on port, on this machine only: the
// door is what others reach.
export function serveFolder(folder, port, name) {
  const root = resolve(folder);
  // find returns the file an address stands for, if there is one.
  async function find(path) {
    const at = normalize(join(root, path));
    // Never a file outside the folder.
    if (at !== root && !at.startsWith(root + sep)) return null;
    for (const candidate of [at, join(at, "index.html"), `${at}.html`]) {
      if (await isFile(candidate)) return candidate;
    }
    return null;
  }
  return createServer(async (req, res) => {
    let path;
    try {
      path = decodeURIComponent(new URL(req.url, "http://localhost").pathname);
    } catch {
      path = "/";
    }
    const file = await find(path);
    if (!file) {
      res.writeHead(404, { "Content-Type": "text/plain; charset=utf-8" }).end("There is no page here\n");
      return;
    }
    res.writeHead(200, { "Content-Type": TYPES[extname(file).toLowerCase()] ?? "application/octet-stream", "Cache-Control": "no-store" });
    createReadStream(file).pipe(res);
  }).listen(port, "127.0.0.1", () => console.log(`The ${name} is listening`));
}
