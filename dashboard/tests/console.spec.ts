import { test, expect, Page } from "@playwright/test";
test("protected route and login validation", async ({ page }) => {
  await page.goto("/clients");
  await expect(page).toHaveURL(/login$/);
  await page.waitForLoadState("networkidle");
  if (process.env.E2E_SHOTS)
    for (const width of [1440, 1280, 768, 390]) {
      await page.setViewportSize({ width, height: 900 });
      await page.screenshot({
        caret: "initial",
        path: ".next/screens/login" + width + ".png",
      });
    }
  await page.getByLabel("Email").fill("invalid");
  await page.locator("[name=password]").fill("invalid");
  await page.getByText("Sign in", { exact: true }).click();
  await expect(page.locator("p[role=alert]")).toContainText("valid email");
});
async function login(page: Page) {
  await page.goto("/login");
  await page.getByLabel("Email").fill(process.env.E2E_EMAIL!);
  await page.locator("[name=password]").fill(process.env.E2E_PASSWORD!);
  await page.getByText("Sign in", { exact: true }).click();
  await expect(page.getByRole("heading", { name: "Overview" })).toBeVisible();
}
test("isolated console walkthrough", async ({ page }) => {
  test.skip(process.env.E2E_FIXTURE !== "1");
  const errors: string[] = [];
  page.on("pageerror", (err) => errors.push(err.message));
  page.on("console", (m) => {
    if (m.type() === "error" && !m.text().includes("Failed to load resource"))
      errors.push(m.text().slice(0, 100));
  });
  await login(page);
  for (const path of [
    "login",
    "overview",
    "clients",
    "routes",
    "backends",
    "plans",
    "api-keys",
    "monitoring",
    "resilience",
    "audit-logs",
    "settings",
  ]) {
    if (path === "login") continue;
    await page.goto(path === "overview" ? "/" : "/" + path);
    await page.waitForLoadState("networkidle");
    if (path === "resilience")
      await page.getByText("Edit resilience", { exact: true }).click();
    if (path === "audit-logs")
      await page.getByText("Inspect", { exact: true }).first().click();
    if (path === "overview") {
      if (!process.env.E2E_PROM)
        await expect(page.getByText("Prometheus unavailable")).toBeVisible();
      if (!process.env.E2E_PROM)
        await expect(
          page.getByText("No samples in this window").first(),
        ).toBeVisible();
      else
        await expect(
          page.locator(".recharts-line-curve").first(),
        ).toBeVisible();
    }
    for (const width of [1440, 1280, 768, 390]) {
      await page.setViewportSize({ width, height: 900 });
      await page.evaluate(() => new Promise<void>(done =>
        requestAnimationFrame(() => requestAnimationFrame(() => done()))));
      expect(
        await page.evaluate(() => document.documentElement.scrollWidth),
        path,
      ).toBeLessThanOrEqual(width);
      if (process.env.E2E_SHOTS)
        await page.screenshot({
          path: ".next/screens/" + path + width + ".png",
        });
    }
  }
  expect(errors).toEqual([]);
});
test("client, search, one-time key and conflict", async ({ page }) => {
  test.skip(process.env.E2E_FIXTURE !== "1");
  await login(page);
  await page.goto("/clients");
  await page.getByText("Create Client", { exact: true }).click();
  const dialog = page.getByRole("dialog");
  const name = "Fixture " + Date.now();
  await dialog.locator("[name=name]").fill("  ");
  await dialog.locator("select").selectOption({ index: 1 });
  await dialog.getByText("Create", { exact: true }).click();
  await expect(dialog.getByRole("alert")).toBeVisible();
  await dialog.locator("[name=name]").fill(name);
  await dialog.getByText("Create", { exact: true }).click();
  await page.getByRole("searchbox").fill(name);
  await page.getByText(name, { exact: true }).click();
  await page.getByText("Generate key", { exact: true }).click();
  await dialog.locator("[name=name]").fill("Temporary");
  await dialog.getByText("Generate key", { exact: true }).click();
  await expect(dialog.locator("pre")).toHaveCount(1);
  await page.keyboard.press("Escape");
  await page.getByText("I saved my key").click();
  await expect(page.locator("pre")).toHaveCount(0);
  await page.route("**/api/clients/*", (route) =>
    route.request().method() === "PATCH"
      ? route.fulfill({
          status: 409,
          json: { error: { message: "Stale", code: "conflict" } },
        })
      : route.continue(),
  );
  page.on("dialog", (d) => d.accept());
  await page.getByText("Edit", { exact: true }).click();
  await dialog.locator("[name=name]").fill("Changed");
  await dialog.getByText("Save changes").click();
  await expect(dialog.getByText("Reload latest")).toBeVisible();
  await expect(dialog.locator("[name=name]")).toHaveValue("Changed");
});
