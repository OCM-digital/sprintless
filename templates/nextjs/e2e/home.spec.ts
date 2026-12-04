import { expect, test } from "@playwright/test";

test("the front page greets through the backend", async ({ page }) => {
  await page.goto("/");
  await page.getByLabel("Your name").fill("Anna");
  await page.getByRole("button", { name: "Greet me" }).click();
  await expect(page.getByRole("status")).toHaveText("Hello, Anna.");
});
