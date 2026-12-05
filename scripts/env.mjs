import { existsSync } from "node:fs";
import { resolve } from "node:path";

if (!existsSync(".env")) {
  console.error('Missing .env; run "make setup" first.');
  process.exit(1);
}
process.loadEnvFile(".env");

export const environment = {
  ...process.env,
  DATABASE_PATH: resolve(process.env.DATABASE_PATH || `${process.env.CONFIG_DIR || "config"}/constellarr.db`),
  HTTP_ADDR: `127.0.0.1:${process.env.APP_PORT || "8080"}`,
  API_PROXY_TARGET: `http://127.0.0.1:${process.env.APP_PORT || "8080"}`,
  DOWNLOAD_DIR: resolve(process.env.DOWNLOAD_DIR || "data"),
};
