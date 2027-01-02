import { test, expect } from "@playwright/test";
test("viewer sees configuration without mutation controls", async ({
  page,
}) => {
  test.skip(!process.env.E2E_VIEWER);
  await page.goto("/login");
  await page.getByLabel("Email").fill(process.env.E2E_VIEWER!);
  await page.locator("[name=password]").fill(process.env.E2E_PASSWORD!);
  await page.getByText("Sign in", { exact: true }).click();
  await expect(page.getByRole("heading", { name: "Overview" })).toBeVisible();
  await page.goto("/routes");
  await expect(page.locator("tbody tr").first()).toBeVisible();
  await expect(page.getByText("Create Route")).toHaveCount(0);
  await expect(page.getByText("Actions")).toHaveCount(0);
});
test("route form and loading state", async ({ page }) => {
  test.skip(process.env.E2E_FIXTURE !== "1");
  await page.goto("/login");
  await page.getByLabel("Email").fill(process.env.E2E_EMAIL!);
  await page.locator("[name=password]").fill(process.env.E2E_PASSWORD!);
  await page.getByText("Sign in", { exact: true }).click();
  await expect(page.getByRole("heading", { name: "Overview" })).toBeVisible();
  let release!: () => void;
  const held = new Promise<void>((resolve) => {
    release = resolve;
  });
  await page.route("**/api/routes?*", async (r) => {
    await held;
    await r.continue();
  });
  await page.goto("/routes");
  await expect(page.locator(".loading")).toBeVisible();
  release();
  await page.getByText("Create Route", { exact: true }).click();
  const form = page.getByRole("dialog");
  await form.locator("[name=name]").fill("invalid name");
  await form.locator("[name=path_pattern]").fill("missing-slash");
  await form.locator("[name=permission_id]").selectOption({ index: 1 });
  await form.getByText("Create", { exact: true }).click();
  await expect(form.getByRole("alert")).toBeVisible();
});
