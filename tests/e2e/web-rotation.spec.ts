import { test, expect, Page } from "@playwright/test";
import { spawn, ChildProcess } from "child_process";
import * as fs from "fs";
import * as http from "http";
import * as os from "os";
import * as path from "path";
import { AddressInfo } from "net";

// Web lane of the profile-switch rule: after a profile switch no screen shows
// data read under the old profile. Cost Explorer is the owner's reported case:
// the costs screen kept the old profile's numbers.
//
// The demo refuses profile switches, so this spec boots its own server on two
// read-only profiles from a temporary AWS config whose every endpoint is
// AWS_ENDPOINT_URL: a local server answering Cost Explorer as two accounts,
// told apart by the SigV4 credential scope
// (Credential=<key>/<date>/<region>/<service>/aws4_request) the SDK signs each
// request with. Calls it does not model are refused with AccessDenied.

const REPO_ROOT = path.resolve(__dirname, "..", "..");
const BIN = path.join(REPO_ROOT, "a9s");
const PROFILE_A = "example-readonly";
const PROFILE_B = "example-readonly-b";
const KEY_A = "AKIAIOSFODNN7EXAMPLE";
const KEY_B = "AKIAI44QH8DHBEXAMPLE";
// Cost Explorer SERVICE values; the grid strips the "Amazon " prefix.
const SERVICE: Record<string, string> = { [KEY_A]: "Amazon Lightsail", [KEY_B]: "Amazon Kendra" };
const LABEL_A = "Lightsail";
const LABEL_B = "Kendra";

type CEInput = {
  TimePeriod: { Start: string; End: string };
  Granularity: string;
  GroupBy?: { Type: string; Key: string }[];
  Metrics: string[];
};

// GetCostAndUsage: one ResultsByTime entry per period of TimePeriod at
// Granularity, one Group keyed by each GroupBy dimension, every requested
// metric filled.
function costAndUsage(service: string, input: CEInput): unknown {
  const keys = (input.GroupBy || []).map((g) =>
    g.Key === "SERVICE" ? service : g.Key === "REGION" ? "us-east-1" : `${service}-${g.Key}`,
  );
  const metrics: Record<string, { Amount: string; Unit: string }> = {};
  for (const m of input.Metrics) metrics[m] = { Amount: "321.5", Unit: "USD" };
  const results: unknown[] = [];
  const end = new Date(input.TimePeriod.End + "T00:00:00Z");
  for (let p = new Date(input.TimePeriod.Start + "T00:00:00Z"); p < end; ) {
    const next = new Date(p);
    if (input.Granularity === "MONTHLY") next.setUTCMonth(next.getUTCMonth() + 1);
    else next.setUTCDate(next.getUTCDate() + 1);
    results.push({
      TimePeriod: { Start: p.toISOString().slice(0, 10), End: next.toISOString().slice(0, 10) },
      Total: {},
      Groups: [{ Keys: keys, Metrics: metrics }],
      Estimated: false,
    });
    p = next;
  }
  return { ResultsByTime: results };
}

function startWorld(): Promise<http.Server> {
  const server = http.createServer((req, res) => {
    let body = "";
    req.on("data", (c) => (body += c));
    req.on("end", () => {
      const scope = /Credential=([^/]+)\//.exec(req.headers.authorization || "");
      const key = scope ? scope[1] : "";
      const target = String(req.headers["x-amz-target"] || "");
      if (target.startsWith("AWSInsightsIndexService.")) {
        const op = target.slice("AWSInsightsIndexService.".length);
        res.setHeader("Content-Type", "application/x-amz-json-1.1");
        if (op === "GetCostAndUsage" || op === "GetCostAndUsageWithResources") {
          res.end(JSON.stringify(costAndUsage(SERVICE[key], JSON.parse(body))));
        } else if (op === "GetAnomalies") {
          res.end(JSON.stringify({ Anomalies: [] }));
        } else {
          res.end("{}");
        }
        return;
      }
      if (target) {
        res.statusCode = 400;
        res.setHeader("Content-Type", "application/x-amz-json-1.1");
        res.end(JSON.stringify({ __type: "AccessDeniedException", message: "not modelled" }));
        return;
      }
      res.statusCode = 403;
      res.setHeader("Content-Type", "text/xml");
      res.end(
        "<ErrorResponse><Error><Type>Sender</Type><Code>AccessDenied</Code><Message>not modelled</Message></Error><RequestId>r</RequestId></ErrorResponse>",
      );
    });
  });
  return new Promise((resolve) => server.listen(0, "127.0.0.1", () => resolve(server)));
}

function startApp(worldURL: string, dir: string): Promise<{ child: ChildProcess; url: string }> {
  const cfg = path.join(dir, "config");
  const creds = path.join(dir, "credentials");
  fs.writeFileSync(
    cfg,
    `[profile ${PROFILE_A}]\nregion = us-east-1\n\n[profile ${PROFILE_B}]\nregion = us-east-1\n`,
  );
  fs.writeFileSync(
    creds,
    `[${PROFILE_A}]\naws_access_key_id = ${KEY_A}\naws_secret_access_key = wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY\n\n` +
      `[${PROFILE_B}]\naws_access_key_id = ${KEY_B}\naws_secret_access_key = je7MtGbClwBF/2Zp9Utk/h3yCo8nvbEXAMPLEKEY\n`,
  );
  const env: NodeJS.ProcessEnv = { ...process.env };
  for (const k of [
    "AWS_PROFILE",
    "AWS_DEFAULT_PROFILE",
    "AWS_ACCESS_KEY_ID",
    "AWS_SECRET_ACCESS_KEY",
    "AWS_SESSION_TOKEN",
    "AWS_REGION",
    "AWS_DEFAULT_REGION",
    "A9S_E2E_PROFILE",
  ]) {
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

async function press(page: Page, key: string): Promise<void> {
  await Promise.all([
    page.waitForResponse((r) => r.url().includes("/action") && r.request().method() === "POST", {
      timeout: 15_000,
    }),
    page.keyboard.press(key),
  ]);
}

async function command(page: Page, cmd: string): Promise<void> {
  await page.keyboard.press(":");
  await page.keyboard.type(cmd);
  await press(page, "Enter");
}

test.describe("profile switch on the costs screen (web)", () => {
  let world: http.Server;
  let app: { child: ChildProcess; url: string };
  let dir: string;

  test.beforeAll(async () => {
    dir = fs.mkdtempSync(path.join(os.tmpdir(), "a9s-e2e-rotation-"));
    world = await startWorld();
    app = await startApp(`http://127.0.0.1:${(world.address() as AddressInfo).port}`, dir);
  });

  test.afterAll(async () => {
    app?.child.kill();
    await new Promise((r) => world?.close(r));
    fs.rmSync(dir, { recursive: true, force: true });
  });

  test("after switching profile the costs screen shows the new profile's numbers at its root frame", async ({ page }) => {
    test.setTimeout(90_000);
    await page.goto(app.url);
    await expect(page.locator(".menu-entry").first()).toBeVisible();

    await command(page, "costs");
    await expect(page.locator(".costs-table")).toContainText(LABEL_A, { timeout: 20_000 });
    await press(page, "Enter");
    await expect(page.locator(".costs-breadcrumb")).toContainText(LABEL_A);

    // The web selector does not switch profile on Enter or click
    // (handleActionSelect has no selector branch), so the switch goes through
    // the page's own sendAction with the action the controller takes for it.
    await Promise.all([
      page.waitForResponse((r) => r.url().includes("/action") && r.request().method() === "POST", {
        timeout: 30_000,
      }),
      page.evaluate(
        (profile) => (window as unknown as { sendAction: (k: string, a: string) => void }).sendAction("select-profile", profile),
        PROFILE_B,
      ),
    ]);

    await page.reload();
    await expect(page.locator(".hdr-profile"), "the profile switch did not happen").toHaveText(PROFILE_B, {
      timeout: 20_000,
    });

    // The page is re-rendered from the server's state, so what it shows is
    // what the session holds, not a fragment the browser kept.
    await expect
      .poll(
        async () => {
          await page.reload();
          return (await page.locator("#main").textContent()) || "";
        },
        { timeout: 30_000, message: `the costs screen never showed ${PROFILE_B}'s numbers` },
      )
      .toContain(LABEL_B);
    const main = page.locator("#main");
    await expect(main.locator(".costs-table")).toBeVisible();
    await expect(main, `${PROFILE_A}'s numbers are still on the costs screen`).not.toContainText(LABEL_A);
    await expect(main.locator(".costs-breadcrumb"), "the costs screen is not on its root frame").toHaveCount(0);
  });
});
