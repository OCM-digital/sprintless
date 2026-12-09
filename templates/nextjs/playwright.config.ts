import { defineConfig } from "@playwright/test";

// Each run can have its own port, so several runs fit on one machine.
const port = process.env.PORT ?? "3000";

export default defineConfig({
  // e2e/ holds the browser tests and crawl/ the one that follows every link.
  testDir: ".",
  testMatch: "**/*.spec.ts",
  use: { baseURL: `http://localhost:${port}` },
  // The tests start the website themselves, or use one that is already running.
  webServer: {
    command: "npm run dev",
    url: `http://localhost:${port}/api/health`,
    reuseExistingServer: true,
  },
});
