import assert from "node:assert/strict";
import { readdir, readFile } from "node:fs/promises";
import { createRequire } from "node:module";
import { runInThisContext } from "node:vm";

// Use the local Playwright installation, not an application dependency.
const { chromium } = createRequire(import.meta.url)("playwright");
const [, , address, ...names] = process.argv;
const { origin, hostname, protocol } = new URL(address);
assert(protocol === "http:" && hostname === "127.0.0.1", "Use an isolated loopback Next.js build");
const files = (await readdir(import.meta.dirname)).filter(file => file.endsWith(".browser.js")).sort();
const selected = names.length ? names.map(name => name + ".browser.js") : files;
for (const file of selected) assert(files.includes(file), "Unknown fixture: " + file);

const browser = await chromium.launch({ args: ["--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1"] });
console.log("Chromium", browser.version());
try {
  for (const file of selected) {
    const context = await browser.newContext({ serviceWorkers: "block" });
    const unexpected = [];
    try {
      // Share a clipboard between the fixture's tabs, never with the desktop.
      let clipboard = "";
      await context.exposeFunction("readLocalClipboard", () => clipboard);
      await context.exposeFunction("writeLocalClipboard", value => { clipboard = value; });
      await context.addInitScript(() => {
        Object.defineProperty(navigator, "clipboard", { configurable: true, value: {
          readText: () => window.readLocalClipboard(),
          writeText: value => window.writeLocalClipboard(value),
        } });
      });
      // Fixture handlers take priority. Only UI reads may reach Next.js.
      await context.route("**/*", route => {
        const request = route.request();
        const url = new URL(request.url());
        if (url.origin === origin && request.method() === "GET" && !/^\/(api|g)(\/|$)/.test(url.pathname)) {
          return route.continue();
        }
        unexpected.push(request.method() + " " + url.pathname);
        return route.abort();
      });
      await context.routeWebSocket("**/*", socket => {
        unexpected.push("WebSocket");
        socket.close();
      });
      context.on("weberror", event => unexpected.push(event.error().message));
      const page = await context.newPage();
      if (file === "theme-menu.browser.js") {
        await page.route(origin + "/api/v1/auth/setup", route => route.fulfill({ json: { data: { required: false } } }));
        await page.goto(origin + "/login");
      } else {
        await page.goto(origin + "/icon.svg");
      }
      const source = await readFile(new URL(file, import.meta.url), "utf8");
      await runInThisContext(source, { filename: file })(page);
    } finally {
      await context.close();
    }
    assert.deepEqual(unexpected, [], file + ": unhandled requests or page errors");
    console.log("PASS", file);
  }
} finally {
  await browser.close();
}
