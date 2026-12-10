// Reads every page in site/ as the file it is, without a browser: each must
// be a whole page, and everything it points at on the website must be there.
// What a visitor sees is tested in e2e/, and links are followed in crawl/.
import assert from "node:assert/strict";
import { existsSync, readdirSync, readFileSync, statSync } from "node:fs";
import { dirname, join, relative } from "node:path";
import { test } from "node:test";

const root = "site";
const pages = readdirSync(root, { recursive: true })
  .map((name) => join(root, name))
  .filter((path) => path.endsWith(".html"));

// there says whether an address on the website leads to a file in site/.
function there(page, address) {
  const path = decodeURIComponent(address.split(/[?#]/)[0]);
  if (!path) return true; // only a place on the same page
  const at = path.startsWith("/") ? join(root, path) : join(dirname(page), path);
  return [at, join(at, "index.html"), `${at}.html`].some((file) => existsSync(file) && statSync(file).isFile());
}

test("there is a front page", () => {
  assert.ok(existsSync(join(root, "index.html")), "site/index.html is missing");
});

for (const page of pages) {
  const name = relative(root, page);
  const html = readFileSync(page, "utf8").replace(/<!--[\s\S]*?-->/g, "");

  test(`${name} is a whole page`, () => {
    assert.match(html, /^\s*<!doctype html>/i, "it does not start with <!doctype html>");
    assert.match(html, /<html[^>]*\slang="[a-z-]+"/i, "<html> does not say which language the page is in");
    assert.match(html, /<meta[^>]*charset=/i, "it does not say how it is written: <meta charset>");
    assert.match(html, /<meta[^>]*name="viewport"/i, "it has no <meta name=\"viewport\">, so it is tiny on a phone");
    assert.match(html, /<title>\s*\S[\s\S]*?<\/title>/i, "it has no <title>");
  });

  test(`${name} describes its pictures`, () => {
    // alt="" is right for a picture that is only decoration; no alt at all is not.
    const bare = [...html.matchAll(/<img\b[^>]*>/gi)].map((m) => m[0]).filter((img) => !/\salt=/i.test(img));
    assert.deepEqual(bare, [], "pictures without alt");
  });

  test(`${name} points at files that are there`, () => {
    const missing = [...html.matchAll(/\s(?:href|src)="([^"]*)"/gi)]
      .map((m) => m[1])
      // Other websites, mail and the like are not ours to check.
      .filter((address) => !/^([a-z][a-z0-9+.-]*:|\/\/)/i.test(address))
      .filter((address) => !there(page, address));
    assert.deepEqual(missing, [], "addresses that lead to nothing in site/");
  });
}
