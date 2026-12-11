// Run with Playwright CLI on a local Cloudex page. All API responses are fixtures.
async page => {
  const origin = await page.evaluate(() => window.location.origin);
  const base = origin + "/api/v1";
  const pattern = base + "/**";
  const recent = Array.from({ length: 100 }, (_, i) => ({
    id: `recent-${i}`, workspace_id: "newer-fixture", type: "start", status: "succeeded",
    target_generation: 1, attempts: 1, error: "", created_at: "2026-01-05T00:00:00Z",
  }));
  let inFlight = 2; // The older queued and running operations are outside the recent list.
  let summaryUnavailable = false;
  let releaseSummary;
  const holdSummary = new Promise(resolve => { releaseSummary = resolve; });

  await page.setExtraHTTPHeaders({ "accept-language": "en-US,en;q=0.9" });
  await page.route(pattern, async route => {
    const path = new URL(route.request().url()).pathname.slice(new URL(base).pathname.length);
    const data = value => route.fulfill({ json: { data: value } });
    if (path === "/auth/setup") return data({ required: false });
    if (path === "/auth/session") return data({ username: "fixture" });
    if (path === "/settings") return data({
      workspace_image: "workspace:fixture", ssh_host: "", ssh_bind: "127.0.0.1", agent_public_address: "",
      codex_config_toml: "", codex_agents_md: "",
    });
    if (path === "/workspaces" || path === "/hosts") return data([]);
    if (path === "/operations") return data(recent);
    if (path === "/operations/summary") {
      await holdSummary;
      if (summaryUnavailable) {
        return route.fulfill({ status: 503, json: { error: { code: "UNAVAILABLE", message: "Temporarily unavailable" } } });
      }
      return data({ in_flight: inFlight });
    }
    return route.fulfill({ status: 404, json: { error: { code: "NOT_FOUND", message: "Not found" } } });
  });

  try {
    await page.goto(origin + "/workspaces");
    const summary = page.getByRole("region", { name: "Host and workspace summary" });
    const count = summary.locator(".stat").filter({ hasText: "Operations in flight" }).locator(".stat-value");
    const activity = page.getByRole("region", { name: "Recent operations" });
    const rows = activity.getByRole("listitem");
    await rows.first().waitFor();
    if (await count.textContent() !== "—") throw new Error("Missing in-flight data was shown as a count");
    if (await rows.count() !== 5) throw new Error("The recent operation panel changed its display limit");

    releaseSummary();
    await count.filter({ hasText: /^2$/ }).waitFor();
    summaryUnavailable = true;
    await count.filter({ hasText: /^—$/ }).waitFor({ timeout: 8000 });
    summaryUnavailable = false;
    inFlight = 0;
    await count.filter({ hasText: /^0$/ }).waitFor({ timeout: 8000 });
    if (await rows.count() !== 5) throw new Error("Completing older operations changed the recent panel");
    return { previousInFlight: 2, currentInFlight: 0, recentRows: 5 };
  } finally {
    releaseSummary();
    await page.unroute(pattern);
  }
}
