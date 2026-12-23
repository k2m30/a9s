import { test, expect, Page } from "@playwright/test";
import { spawn, ChildProcess } from "child_process";
import * as fs from "fs";
import * as http from "http";
import * as os from "os";
import * as path from "path";
import { AddressInfo } from "net";

// A click on a profile or region selector item switches the session to that
// item, the same switch select-profile / select-region performs. Building a
// profile's clients only reads the local shared config
// (config.LoadDefaultConfig), so the switch completes against an endpoint that
// refuses every AWS call.

const REPO_ROOT = path.resolve(__dirname, "..", "..");
const BIN = path.join(REPO_ROOT, "a9s");
const PROFILE_A = "example-readonly";
const PROFILE_B = "example-readonly-b";

function startRefusingWorld(): Promise<http.Server> {
  const server = http.createServer((req, res) => {
    req.resume();
    req.on("end", () => {
      res.statusCode = 403;
      res.setHeader("Content-Type", "text/xml");
      res.end(
        "<ErrorResponse><Error><Type>Sender</Type><Code>AccessDenied</Code><Message>refused</Message></Error><RequestId>r</RequestId></ErrorResponse>",
      );
    });
  });
  return new Promise((resolve) => server.listen(0, "127.0.0.1", () => resolve(server)));
}

function startApp(worldURL: string, dir: string): Promise<{ child: ChildProcess; url: string }> {
  const cfg = path.join(dir, "config");
  const creds = path.join(dir, "credentials");
  fs.writeFileSync(cfg, `[profile ${PROFILE_A}]\nregion = us-east-1\n\n[profile ${PROFILE_B}]\nregion = us-east-1\n`);
  fs.writeFileSync(
    creds,
    `[${PROFILE_A}]\naws_access_key_id = AKIAIOSFODNN7EXAMPLE\naws_secret_access_key = wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY\n\n` +
      `[${PROFILE_B}]\naws_access_key_id = AKIAI44QH8DHBEXAMPLE\naws_secret_access_key = je7MtGbClwBF/2Zp9Utk/h3yCo8nvbEXAMPLEKEY\n`,
  );
  const env: NodeJS.ProcessEnv = { ...process.env };
  for (const k of ["AWS_PROFILE", "AWS_DEFAULT_PROFILE", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_REGION", "AWS_DEFAULT_REGION", "A9S_E2E_PROFILE"]) {
    delete env[k];
  }
  Object.assign(env, {
    A9S_MODE: "web",
    AWS_CONFIG_FILE: cfg,
    AWS_SHARED_CREDENTIALS_FILE: creds,
    AWS_ENDPOINT_URL: worldURL,
    AWS_EC2_METADATA_DISABLED: "true",
    A9S_CONFIG_FOLDER: path.join(dir, "a9s"),
  });
  const child = spawn(BIN, ["-p", PROFILE_A, "--region", "us-east-1", "--web-addr", "127.0.0.1:0"], {
    cwd: REPO_ROOT,
    env,
    stdio: ["ignore", "pipe", "pipe"],
  });
  return new Promise((resolve, reject) => {
    let buf = "";
    const timer = setTimeout(() => {
      child.kill("SIGKILL");
      reject(new Error(`a9s web server did not start:\n${buf}`));
    }, 20_000);
    const onData = (chunk: Buffer) => {
      buf += chunk.toString();
      const m = buf.match(/a9s web server:\s*(\S+)/);
      if (m) {
        clearTimeout(timer);
        resolve({ child, url: m[1] });
      }
    };
    child.stdout?.on("data", onData);
    child.stderr?.on("data", onData);
    child.on("exit", (code) => {
      clearTimeout(timer);
      reject(new Error(`a9s exited early (code ${code}):\n${buf}`));
    });
  });
}

async function click(page: Page, item: string): Promise<void> {
  await Promise.all([
    page.waitForResponse((r) => r.url().includes("/action") && r.request().method() === "POST", { timeout: 15_000 }),
    page.locator(".selector-item", { hasText: item }).click(),
  ]);
  // An action swaps only #main; the header is rendered with the page.
  await page.reload();
}

async function command(page: Page, cmd: string): Promise<void> {
  await page.keyboard.press(":");
  await page.keyboard.type(cmd);
  await Promise.all([
    page.waitForResponse((r) => r.url().includes("/action") && r.request().method() === "POST", { timeout: 15_000 }),
    page.keyboard.press("Enter"),
  ]);
}

test.describe("selector item click (web)", () => {
  let world: http.Server;
  let app: { child: ChildProcess; url: string };
  let dir: string;

  test.beforeAll(async () => {
    dir = fs.mkdtempSync(path.join(os.tmpdir(), "a9s-e2e-selector-"));
    world = await startRefusingWorld();
    app = await startApp(`http://127.0.0.1:${(world.address() as AddressInfo).port}`, dir);
  });

  test.afterAll(async () => {
    app?.child.kill();
    await new Promise((r) => world?.close(r));
    fs.rmSync(dir, { recursive: true, force: true });
  });

  test("clicking a profile, then a region, switches the session to it", async ({ page }) => {
    test.setTimeout(60_000);
    await page.goto(app.url);
    await expect(page.locator(".menu-entry").first()).toBeVisible();

    await command(page, "profile");
    await click(page, PROFILE_B);
    await expect(page.locator(".hdr-profile")).toHaveText(PROFILE_B, { timeout: 15_000 });
    await expect(page.locator(".selector-list")).toHaveCount(0);

    await command(page, "region");
    await click(page, "eu-west-1");
    await expect(page.locator(".hdr-region")).toHaveText("eu-west-1", { timeout: 15_000 });
    await expect(page.locator(".selector-list")).toHaveCount(0);
  });
});
