import { expect, test } from "@playwright/test";

test("the front page is there", async ({ page }) => {
  await page.goto("/");
  await expect(page.getByRole("img", { name: "Sprintless" })).toBeVisible();
  await expect(page.getByText("Gates, not sprints.")).toBeVisible();
  await expect(page.getByRole("heading", { name: "Brand new site, nothing more" })).toBeVisible();
});

test("a page that is not there says so", async ({ page }) => {
  const response = await page.goto("/no-such-page");
  expect(response?.status()).toBe(404);
  await expect(page.getByRole("heading", { name: "There is no page here" })).toBeVisible();
});
