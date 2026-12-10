import { expect, test } from "@playwright/test";

test("the front page is there", async ({ page }) => {
  await page.goto("/");
  await expect(page.getByRole("img", { name: "Sprintless" })).toBeVisible();
  await expect(page.getByText("Gates, not sprints.")).toBeVisible();
  await expect(page.getByRole("heading", { name: "Brand new site, nothing more" })).toBeVisible();
});

test("the backend answers", async ({ request }) => {
  const response = await request.get("/api/greeting?name=Anna");
  expect(await response.json()).toEqual({ message: "Hello, Anna." });
});
