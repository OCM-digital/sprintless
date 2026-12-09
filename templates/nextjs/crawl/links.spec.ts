import { expect, test } from "@playwright/test";

// Walks the website the way a visitor could: it opens the front page, follows
// every link that stays on the website, and does the same on each page it
// finds. A page that is not there, answers with an error or breaks while it is
// shown fails the test, and so does a picture or script a page asks for and
// does not get. Links to other websites are not followed.

// A website that makes up pages without end, such as a calendar, stops here.
const MOST_PAGES = 500;

test("every link leads to a page that works", async ({ page, baseURL }) => {
  test.setTimeout(10 * 60 * 1000);
  const home = new URL("/", baseURL).href;
  // Each address to visit, with the page that led to it.
  const found = new Map<string, string>([[home, "the start"]]);
  // What is wrong with each page that has something wrong.
  const problems = new Map<string, string[]>();
  let tooMany = "";

  // What goes wrong while a page is shown is noted against that page.
  let showing = home;
  const broke = (what: string) => problems.set(showing, [...(problems.get(showing) ?? []), what]);
  page.on("pageerror", (error) => broke(`broke while it was shown: ${error.message}`));
  page.on("console", (message) => {
    if (message.type() === "error") broke(`wrote an error: ${message.text()}`);
  });

  for (const address of found.keys()) {
    if (found.size > MOST_PAGES) {
      tooMany = `More than ${MOST_PAGES} pages were found, so not all were visited. Raise MOST_PAGES in crawl/links.spec.ts if the website is that big.\n\n`;
      break;
    }
    showing = address;
    let response;
    try {
      response = await page.goto(address, { waitUntil: "load" });
    } catch (error) {
      // Not a page a browser shows, such as a file to download: ask for it plainly.
      response = await page.request.get(address).catch(() => null);
      if (!response) {
        broke(`could not be opened: ${(error as Error).message.split("\n")[0]}`);
        continue;
      }
    }
    if (!response || response.status() >= 400) {
      // The answer says it all; what the browser wrote about it adds nothing.
      problems.set(address, [`answered ${response?.status() ?? "nothing"}`]);
      continue;
    }
    if (!(response.headers()["content-type"] ?? "").includes("html")) continue;
    // Give the page a moment to finish what it starts by itself.
    await page.waitForLoadState("networkidle", { timeout: 5000 }).catch(() => {});

    const links = await page.locator("a[href]").evaluateAll((all) => all.map((a) => (a as HTMLAnchorElement).href));
    for (const link of links) {
      const to = new URL(link);
      to.hash = "";
      if (to.origin === new URL(home).origin && !found.has(to.href)) found.set(to.href, address);
    }
  }

  const report = [...problems].map(([address, what]) => `${address}\n${what.map((w) => `    ${w}\n`).join("")}    linked from ${found.get(address)}`);
  expect(report, `${tooMany}${report.length} of ${found.size} pages have a problem:\n\n${report.join("\n\n")}\n`).toEqual([]);
  expect(tooMany).toBe("");
});
