import { expect, test } from "@playwright/test";

test("the front page is there", async ({ page }) => {
  await page.goto("/");
  await expect(page.getByRole("img", { name: "Sprintless" })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Brand new app, nothing more" })).toBeVisible();
});

// Every part of the project in one go: the app sends the note to the API,
// the worker counts its words, and the admin takes it away again.
test("a note goes from the app through the worker to the admin", async ({ page }) => {
  const text = `Buy milk ${Date.now()}`;
  await page.goto("/");
  await page.getByLabel("Write a note").fill(text);
  await page.getByRole("button", { name: "Add" }).click();
  const note = page.getByRole("listitem").filter({ hasText: text });
  await expect(note).toContainText("3 words");

  await page.getByRole("link", { name: "The admin" }).click();
  await expect(page).toHaveURL(/\/admin\/$/);
  await page.getByRole("button", { name: `Remove "${text}"` }).click();
  await expect(page.getByText(text)).toHaveCount(0);

  await page.getByRole("link", { name: "The app" }).click();
  await expect(page.getByRole("heading", { name: "Brand new app, nothing more" })).toBeVisible();
  await expect(page.getByText(text)).toHaveCount(0);
});

test("a page that is not there says so", async ({ page }) => {
  const response = await page.goto("/no-such-page");
  expect(response?.status()).toBe(404);
});
