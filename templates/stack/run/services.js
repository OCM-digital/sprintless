// The containers in infra/compose.yaml: started for a folder, asked where
// they are, and stopped again.
//
// Every folder the project is in has a set of its own, named after the
// folder, with its data in .data/ there. So a second copy of the project, such as
// the fresh one Sprintless tests each commit in, never touches the first.
import { spawn, spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import { mkdirSync } from "node:fs";
import { userInfo } from "node:os";
import { basename, join, resolve } from "node:path";

const root = resolve(import.meta.dirname, "..");

// setName is what Docker calls a folder's set of containers: the folder's
// name, and a mark of where it is, since two folders can share a name.
export function setName(folder, kind = "") {
  const name = basename(folder).toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "") || "project";
  const where = createHash("sha256").update(folder).digest("hex").slice(0, 8);
  return [name, where, kind].filter(Boolean).join("-");
}

// A machine without Docker gives the database's address instead.
const noDocker = `This project keeps its database in a container, and Docker is not answering on this machine.
Install Docker and start it, or set DATABASE_URL to a PostgreSQL database that is already there.`;

function docker(args, options = {}) {
  return spawnSync("docker", args, { encoding: "utf8", ...options });
}

// startServices starts what the project needs and returns where it is. kind
// names a set beside the folder's own: the tests use "test", so they never
// share a database with a `make up` in the same folder.
//
// With DATABASE_URL set nothing is started: that database is used as it is.
export async function startServices({ kind = "", quiet = false } = {}) {
  if (process.env.DATABASE_URL) {
    return { databaseUrl: process.env.DATABASE_URL, stop() {}, stopAndWait() {} };
  }
  if (docker(["compose", "version"]).status !== 0 || docker(["info"]).status !== 0) {
    throw new Error(noDocker);
  }
  const set = setName(root, kind);
  const data = join(root, ".data", kind || "dev");
  // Made here, so it is the developer's and not root's.
  mkdirSync(join(data, "db"), { recursive: true });
  const { uid, gid } = userInfo();
  const compose = ["compose", "--project-name", set, "--file", join(root, "infra", "compose.yaml")];
  const env = { ...process.env, DOCKER_USER: `${uid}:${gid}`, DATA_DIR: data };

  // Only the one that started the containers stops them: a test run beside
  // a `make up` leaves that one's database running.
  const before = docker([...compose, "ps", "--quiet", "--status", "running"], { env });
  const mine = before.stdout.trim() === "";

  const up = docker([...compose, "up", "--detach", "--wait", "--quiet-pull"], { env, stdio: quiet ? "pipe" : "inherit" });
  if (up.status !== 0) {
    throw new Error(`The containers did not start.${quiet ? `\n${up.stderr}` : ""}`);
  }
  const at = docker([...compose, "port", "db", "5432"], { env }).stdout.trim();
  const port = at.slice(at.lastIndexOf(":") + 1);
  if (!port) throw new Error("Docker did not say which port the database is on.");

  return {
    databaseUrl: `postgres://app:local-only@127.0.0.1:${port}/app`,
    // stop does not wait: whatever stops this program may not give it the
    // time, so Docker is asked by a program of its own that outlives this one.
    stop() {
      if (mine) down(set, { stdio: "ignore", detached: true }).unref();
    },
    // stopAndWait is for a program that ends by itself, and may be followed
    // at once by one that starts the same containers.
    stopAndWait() {
      if (mine) spawnSync("docker", ["compose", "--project-name", set, "down", "--timeout", "5"], { cwd: "/", stdio: "ignore" });
    },
  };
}

// down takes a set of containers away, by its name alone and from no
// folder: the folder may be gone by the time Docker gets to it, as the
// fresh copy Sprintless tests a commit in is.
function down(set, options) {
  return spawn("docker", ["compose", "--project-name", set, "down", "--timeout", "5"], { cwd: "/", ...options });
}

// stopServices stops the folder's containers, whoever started them. For
// `make down`, after a `make up` that was killed.
export function stopServices() {
  for (const kind of ["", "test"]) {
    spawnSync("docker", ["compose", "--project-name", setName(root, kind), "down", "--timeout", "5"], { cwd: "/", stdio: "inherit" });
  }
}
