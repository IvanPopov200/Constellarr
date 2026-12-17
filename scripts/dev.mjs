import { spawn, spawnSync } from "node:child_process";
import { existsSync } from "node:fs";
import { delimiter } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { ensureMediaFixture, findTool, subtitleBin } from "./native.mjs";

if (process.argv.includes("--test")) {
  const testEnvironment = { ...process.env };
  for (const name of ['CONSTELLARR_CLOUD_URL', 'OMDB_PROXY_URL', 'OMDB_URL', 'OMDB_API_KEY', 'OMDB_POSTER_URL', 'JELLYFIN_URL', 'JELLYFIN_API_KEY', 'JELLYFIN_PUBLIC_URL', 'IMPORT_WEBHOOK_URL']) {
    testEnvironment[name] = '';
  }
  const helper = testEnvironment.TEST_FFSUBSYNC_PATH || findTool("ffsubsync");
  if (helper) testEnvironment.TEST_FFSUBSYNC_PATH = helper;
  else console.error('ffsubsync is unavailable; real-helper subtitle tests will skip. Run "make setup".');
  const lapse = testEnvironment.TEST_LAPSE_PATH || findTool("lapse");
  if (lapse) testEnvironment.TEST_LAPSE_PATH = lapse;
  try {
    if (!testEnvironment.TEST_MEDIA_VIDEO) testEnvironment.TEST_MEDIA_VIDEO = ensureMediaFixture();
  } catch (error) {
    console.error(`The real-helper media fixture is unavailable: ${error.message}`);
  }
  const result = spawnSync("go", ["-C", "backend", "test", "-tags=nosqlite", "-count=1", "-v", "./..."], {
    stdio: "inherit", env: testEnvironment,
  });
  process.exit(result.status ?? 1);
}

const { environment } = await import("./env.mjs");
if (existsSync(subtitleBin)) environment.PATH = `${subtitleBin}${delimiter}${environment.PATH ?? ""}`;

const grouped = process.platform !== "win32";
const children = [
  spawn("go", ["-C", "backend", "run", "-tags=nosqlite", "./cmd/constellarr"], { stdio: "inherit", env: environment, detached: grouped }),
];
let stopping = false;

function signal(child, name) {
  if (!child.pid) return;
  try {
    if (grouped) process.kill(-child.pid, name);
    else child.kill(name);
  } catch (error) {
    if (error.code !== "ESRCH") console.error(error.message);
  }
}

function stop(code) {
  if (stopping) return;
  stopping = true;
  process.exitCode = code;
  for (const child of children) signal(child, "SIGTERM");
  setTimeout(() => {
    for (const child of children) signal(child, "SIGKILL");
  }, 3000).unref();
}

function watch(child) {
  child.once("exit", (code) => stop(code ?? 1));
  child.once("error", (error) => {
    console.error(error.message);
    stop(1);
  });
}
children.forEach(watch);
process.on("SIGINT", () => stop(0));
process.on("SIGTERM", () => stop(0));
process.on("SIGHUP", () => stop(0));
process.on("exit", () => children.forEach((child) => signal(child, "SIGKILL")));

while (!stopping) {
  try {
    if ((await fetch(`${environment.API_PROXY_TARGET}/healthz`, { signal: AbortSignal.timeout(1000) })).ok) break;
  } catch {}
  await delay(200);
}
if (!stopping) {
  const frontend = spawn("npm", ["--prefix", "frontend", "run", "dev"], { stdio: "inherit", env: environment, detached: grouped });
  children.push(frontend);
  watch(frontend);
}
