import { defineConfig } from "@playwright/test";

// Each run can have its own port, so several runs fit on one machine.
const port = process.env.PORT ?? "4790";

export default defineConfig({
  testDir: "e2e",
  use: { baseURL: `http://localhost:${port}` },
  // The tests start the whole project themselves, as `make up` does, or use
  // one that is already running. It is stopped gently, so it has the time
  // to stop its containers.
  webServer: {
    command: "node run/up.js",
    url: `http://localhost:${port}/`,
    reuseExistingServer: true,
    timeout: 180_000,
    gracefulShutdown: { signal: "SIGTERM", timeout: 10_000 },
  },
});
