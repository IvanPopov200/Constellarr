import { spawnSync } from "node:child_process";
import { existsSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { ensureMediaFixture, findTool, inspectTools, nativeReport, requirementsFile, subtitleBin, subtitleRequirement, subtitleVenv, supportsLapse, toolVersion } from "./native.mjs";

const args = new Set(process.argv.slice(2));

function usage(code) {
  console.log(`Usage: node scripts/setup.mjs [--subtitle-tools | --media-fixture | --help]

Creates .env when missing, installs the isolated subtitle tools, and reports missing native tools.
  --subtitle-tools  install ffsubsync ${subtitleRequirement() || "(pinned)"} and LAPSE (Linux) into bin/subtitle-tools
  --media-fixture   rebuild the synthetic video used by the real-helper tests
  --help            show this message`);
  process.exit(code);
}

function fail(message) {
  console.error(message);
  process.exit(1);
}

function ensureEnvironmentFile() {
  if (existsSync(".env")) return;
  const template = readFileSync(".env.example", "utf8");
  const configured = template
    .replace("APP_UID=1000", `APP_UID=${process.getuid?.() ?? 1000}`)
    .replace("APP_GID=1000", `APP_GID=${process.getgid?.() ?? 1000}`);
  writeFileSync(".env", configured, { mode: 0o600 });
  console.log("Created .env.");
}

function installSubtitleTools() {
  if (supportsLapse && spawnSync("sh", ["scripts/install-lapse.sh", subtitleBin], { stdio: "inherit" }).status !== 0) {
    fail('Installing LAPSE failed. Check the output above and rerun "make subtitle-tools".');
  }
  const requirement = subtitleRequirement();
  const helper = join(subtitleBin, process.platform === "win32" ? "ffsubsync.exe" : "ffsubsync");
  const installed = existsSync(helper) ? toolVersion(helper) : "";
  if (requirement && installed === requirement) {
    console.log(`Subtitle tools ready (ffsubsync ${requirement}).`);
    return;
  }
  const python = findTool("python3") || findTool("python");
  if (!python) fail('Python 3 is required for the subtitle tools; install python3 and rerun "make setup".');
  mkdirSync(dirname(subtitleVenv), { recursive: true });
  if (spawnSync(python, ["-m", "venv", subtitleVenv], { stdio: "inherit" }).status !== 0) {
    fail('"python3 -m venv" failed; on Debian/Ubuntu install the python3-venv package and rerun "make setup".');
  }
  const venvPython = join(subtitleBin, process.platform === "win32" ? "python.exe" : "python");
  if (spawnSync(venvPython, ["-m", "pip", "install", "--disable-pip-version-check", "--no-input", "-r", requirementsFile], { stdio: "inherit" }).status !== 0) {
    fail(`Installing ${requirementsFile} failed; check the output above and rerun "make subtitle-tools".`);
  }
  const version = toolVersion(helper);
  if (requirement && version !== requirement) {
    fail(`ffsubsync ${requirement} was expected but ${version || "no version was installed"}; check ${requirementsFile} and rerun "make subtitle-tools".`);
  }
  console.log(`Installed ffsubsync ${version || requirement} into bin/subtitle-tools.`);
}

if (args.has("--help")) usage(0);
if (args.has("--subtitle-tools")) {
  installSubtitleTools();
} else if (args.has("--media-fixture")) {
  try {
    console.log(`Media fixture: ${ensureMediaFixture({ force: true })}`);
  } catch (error) {
    fail(error.message);
  }
} else if (args.size) {
  usage(2);
} else {
  ensureEnvironmentFile();
  process.loadEnvFile(".env");
  mkdirSync(process.env.CONFIG_DIR || "config", { mode: 0o700, recursive: true });
  mkdirSync(process.env.DOWNLOAD_DIR || "data", { recursive: true });
  installSubtitleTools();
  const report = nativeReport(inspectTools());
  console.log(report.text);
  if (!report.ok) console.log('Some native tools are missing or outdated; the report above lists what to install.');
}
