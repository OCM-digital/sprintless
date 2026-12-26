// make up: everything the project is, running on this machine.
//
//   the containers   what infra/compose.yaml names (the database)
//   the API          services/api, with the database brought up to date
//   the worker       services/worker, which does what the API leaves for later
//   the app          apps/web
//   the admin        apps/admin, under /admin
//   the door         PORT, the only address anyone needs
//
// It stays until it is stopped, and then stops all of it. A program starts
// again by itself when one of its files is saved.
import { spawn } from "node:child_process";
import { existsSync } from "node:fs";
import pg from "pg";
import { migrate } from "../services/api/migrate.js";
import { openDoor } from "./door.js";
import { freePort, isFree } from "./ports.js";
import { startServices } from "./services.js";

// .env is written by Sprintless from the secrets of the environment.
if (existsSync(".env")) process.loadEnvFile(".env");

const port = Number(process.env.PORT ?? 4790);
// What is deployed runs the programs as they are; while developing they
// start again when a file is saved.
const watching = process.env.NODE_ENV !== "production";

const programs = [];
let services;
let stopping = false;

function stop(code) {
  if (stopping) return;
  stopping = true;
  for (const program of programs) program.kill("SIGTERM");
  services?.stop();
  process.exit(code);
}
process.on("SIGINT", () => stop(0));
process.on("SIGTERM", () => stop(0));

function fail(message) {
  console.error(message);
  stop(1);
}

// start runs one of the project's programs, with what it prints named.
function start(name, file, env) {
  const program = spawn(process.execPath, [...(watching ? ["--watch"] : []), file], {
    env: { ...process.env, ...env },
    stdio: ["ignore", "pipe", "pipe"],
  });
  for (const stream of [program.stdout, program.stderr]) {
    stream.setEncoding("utf8");
    stream.on("data", (text) => {
      for (const line of text.split("\n")) if (line.trim()) console.log(`${name.padEnd(6)} | ${line}`);
    });
  }
  program.on("exit", (code) => {
    if (!stopping) fail(`The ${name} stopped by itself (${code}).`);
  });
  programs.push(program);
}

// answers waits until a program answers on its port.
async function answers(name, at) {
  for (let tries = 0; tries < 150; tries++) {
    try {
      await fetch(`http://127.0.0.1:${at}/`);
      return;
    } catch {
      await new Promise((r) => setTimeout(r, 200));
    }
  }
  throw new Error(`The ${name} did not answer.`);
}

try {
  // Said before anything is started, and in the words Sprintless knows a taken port by.
  if (!(await isFree(port))) {
    throw new Error(`Error: listen EADDRINUSE: address already in use :::${port}\nAnother program is on port ${port}. Stop it, or set PORT to another one.`);
  }

  services = await startServices();
  const pool = new pg.Pool({ connectionString: services.databaseUrl });
  const applied = await migrate(pool);
  await pool.end();
  if (applied.length) console.log(`The database got ${applied.join(", ")}`);

  const [api, web, admin] = [await freePort(), await freePort(), await freePort()];
  const database = { DATABASE_URL: services.databaseUrl };
  start("api", "services/api/server.js", { ...database, PORT: String(api) });
  start("worker", "services/worker/worker.js", database);
  start("web", "apps/web/server.js", { PORT: String(web) });
  start("admin", "apps/admin/server.js", { PORT: String(admin) });
  await Promise.all([answers("API", api), answers("app", web), answers("admin", admin)]);

  // Last, so that whoever finds the door open finds everything behind it.
  await openDoor(port, { api, web, admin });
  console.log(`
The app     http://localhost:${port}
The admin   http://localhost:${port}/admin
The API     http://localhost:${port}/api
`);
} catch (error) {
  fail(error.message);
}
