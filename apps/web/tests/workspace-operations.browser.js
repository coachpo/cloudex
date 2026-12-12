// Operation responses may be lost even after the control plane commits a cancellation.
async page => {
  const origin = await page.evaluate(() => location.origin);
  const api = origin + "/api/v1";
  const pattern = api + "/**";
  const path = "/workspaces/fixture";
  const workspace = { id: "fixture", name: "Fixture", assigned_host_id: "host", repo_url: "", branch: "main",
    image: "fixture", cpu_milli: 1000, memory_mb: 512, disk_bytes: 0, generation: 0,
    desired_state: "running", observed_state: "creating" };
  const create = { id: "create", workspace_id: workspace.id, type: "create", status: "queued", attempts: 0,
    target_generation: 1, created_at: "2026-01-02T03:04:05Z" };
  let attempts = 0;
  let confirmed = false;
  let detailUnavailable = false;
  const history = [create];
  await page.setExtraHTTPHeaders({ "accept-language": "en-US" });
  await page.route(pattern, route => {
    const request = route.request();
    const endpoint = request.url().slice(api.length);
    const data = data => route.fulfill({ json: { data } });
    if (endpoint === "/auth/session") return data({ username: "fixture" });
    if (endpoint === "/hosts/host") return data({ id: "host", name: "Host", status: "offline" });
    if (endpoint === path && create.status !== "cancelled") return data(workspace);
    if (endpoint === path + "/operations" || endpoint === "/operations") return data(history);
    if (endpoint === "/operations/summary") return data({ in_flight: 0 });
    if (endpoint === "/operations/create/cancel" && request.method() === "POST") {
      if (++attempts === 1) return data({ ...create, id: "other", status: "cancelled" });
      create.status = "cancelled";
      if (confirmed) return data(create);
      return route.abort();
    }
    if (endpoint === path && detailUnavailable) return route.fulfill({ status: 503, json: { error: { code: "DOWN", message: "Offline" } } });
    if (endpoint === path) return route.fulfill({ status: 404, json: { error: { code: "NOT_FOUND", message: "Missing" } } });
    if (endpoint === "/settings") return data({ workspace_image: "fixture", ssh_host: "", ssh_bind: "",
      agent_public_address: "", codex_agents_md: "", codex_config_toml: "" });
    return data([]);
  });
  try {
    await page.goto(origin + path);
    const cancel = page.getByRole("button", { name: "Cancel", exact: true });
    await cancel.click();
    const alert = page.getByRole("alert").filter({ hasText: "The control plane did not return a response." });
    await alert.waitFor({ timeout: 4000 });
    if (page.url() !== origin + path) throw new Error("A different operation's receipt closed the workspace");
    await cancel.click();
    await page.getByText("Workspace deleted.", { exact: true }).waitFor({ timeout: 5000 });
    await page.getByText("Cancelled", { exact: true }).waitFor();
    if (attempts !== 2 || await cancel.count() || await alert.count()) throw new Error("Cancellation did not settle from history");

    // Neither the cancellation POST nor a detail 404 is available. The
    // scoped operation history is the only confirmation of removal.
    detailUnavailable = true;
    create.status = "queued";
    await page.goto(origin + path);
    await cancel.click();
    await page.getByText("Workspace deleted.", { exact: true }).waitFor({ timeout: 5000 });
    await page.getByText("Cancelled", { exact: true }).waitFor();
    if (attempts !== 3 || await page.getByRole("button", { name: "Rebuild" }).count()) {
      throw new Error("A cancelled Create still exposed workspace controls during a detail outage");
    }

    // A confirmed cancellation redirects immediately. Follow the new history
    // link while the old workspace record is still fresh and reads fail.
    confirmed = true;
    create.status = "queued";
    await page.goto(origin + path);
    await cancel.click();
    await page.waitForURL(origin + "/workspaces");
    const recent = page.getByRole("region", { name: "Recent operations" });
    await recent.getByRole("link").first().click();
    await page.waitForURL(origin + path);
    await page.getByText("Cancelled", { exact: true }).waitFor({ timeout: 5000 });
    if (await page.getByRole("button", { name: "Rebuild" }).count()) throw new Error("Confirmed cancellation restored active controls");
    await page.getByText("Workspace deleted.", { exact: true }).waitFor();
    confirmed = false;
    detailUnavailable = false;
    history[0] = { ...create, status: "succeeded", attempts: 1 };
    history.unshift({ ...create, id: "delete", type: "delete", status: "succeeded", purge: false, attempts: 1 });
    history.unshift({ ...create, id: "cleanup", type: "purge-retained-volumes", status: "queued" });
    await page.goto(origin + "/workspaces");
    await recent.getByRole("link").first().click();
    await page.waitForURL(origin + path);
    await page.getByText("Volumes retained at deletion", { exact: true }).waitFor();
    await page.getByText("Queued", { exact: true }).waitFor();
    if (await cancel.count()) throw new Error("Deleted Workspace history exposed controls");
    history[0] = { ...history[0], status: "failed", error: "Volume in use" };
    await page.getByText("Volume in use", { exact: true }).waitFor({ timeout: 5000 });
    detailUnavailable = true;
    await page.reload();
    await page.getByText("Workspace deleted.", { exact: true }).waitFor({ timeout: 5000 });
    await page.getByText("Volume in use", { exact: true }).waitFor();
    if (await cancel.count()) throw new Error("History fallback exposed cancellation controls");
  } finally {
    await page.goto("about:blank");
    await page.unroute(pattern);
  }
}
