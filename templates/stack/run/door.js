// The door: the one address the whole project is behind. The app, the admin
// and the API each run as a program of their own, on a port only this
// machine knows; the door listens on PORT and passes each request on.
//
// So a browser needs one address only, and the app reaches the API at its
// own address, under /api. That is also how Sprintless shows the project
// to someone else: through one port.
import { createServer, request } from "node:http";

// route says which program an address belongs to, and what the address is
// called there. The API keeps /api in its addresses; the admin's are its
// own, without /admin.
export function route(path) {
  if (path === "/api" || path.startsWith("/api/") || path.startsWith("/api?")) return { to: "api", path };
  if (path === "/admin") return { redirect: "/admin/" };
  if (path.startsWith("/admin/") || path.startsWith("/admin?")) return { to: "admin", path: path.slice("/admin".length) };
  return { to: "web", path };
}

// openDoor listens on port and passes requests on to the ports in programs
// ({ api, admin, web }). It resolves when the door is open.
export function openDoor(port, programs) {
  const door = createServer((req, res) => {
    const where = route(req.url);
    if (where.redirect) {
      res.writeHead(308, { Location: where.redirect }).end();
      return;
    }
    const passed = request(
      { host: "127.0.0.1", port: programs[where.to], method: req.method, path: where.path, headers: req.headers },
      (answer) => {
        res.writeHead(answer.statusCode, answer.headers);
        answer.pipe(res);
      },
    );
    passed.on("error", () => {
      if (!res.headersSent) res.writeHead(502, { "Content-Type": "text/plain; charset=utf-8" });
      res.end(`The ${where.to} is not answering. It may be starting again after a change.\n`);
    });
    req.pipe(passed);
  });
  return new Promise((resolve, reject) => {
    door.on("error", reject);
    door.listen(port, () => resolve(door));
  });
}
