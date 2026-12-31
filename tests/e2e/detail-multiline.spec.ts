import { test, expect } from "@playwright/test";
import { readServer } from "./server";

const server = readServer();
test.skip(server.live, "demo-only spec");

// User data is a script: the web page gives each of its lines its own row, as
// the terminal does.
test("demo ec2 detail: user data on its lines", async ({ page }) => {
  await page.goto(server.url);
  await page.locator(".menu-entry", { hasText: "EC2 Instances" }).first().click();
  await page.locator(".list-table tbody tr").first().click();
  await page.keyboard.press("Enter");
  const rows = page.locator(".field-row.sub .field-value");
  for (const line of ["#!/bin/bash", "set -euo pipefail", "yum update -y"]) {
    await expect(rows.filter({ hasText: line })).toHaveText([line]);
  }
});
