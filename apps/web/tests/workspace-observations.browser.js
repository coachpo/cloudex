// Playwright with a synthetic Host. The Reset finishes between two running observations.
async page => {
  const origin = await page.evaluate(() => location.origin);
  const api = origin + "/api/v1";
  const path = "/workspaces/fixture";
  const workspace = {
    id: "fixture", name: "Fixture", assigned_host_id: "host", repo_url: "", branch: "main", image: "fixture",
    cpu_milli: 1000, memory_mb: 512, disk_bytes: 0, generation: 1, desired_state: "running", observed_state: "running",
  };
  const host = { id: "host", name: "Host", status: "online", reachable: true, healthy: true };
  let slow, refused = false, truncated = false;
  const pattern = api + "/**";
  const failure = "Fixture observation unavailable";
  const expect = (condition, message) => { if (!condition) throw new Error(message); };
  await page.setExtraHTTPHeaders({ "accept-language": "en-US" });
  await page.route(pattern, route => {
    const endpoint = route.request().url().slice(api.length);
    const data = data => route.fulfill({ json: { data } });
    if (endpoint === "/auth/session") return data({ username: "fixture" });
    if (endpoint === "/hosts/host") return data(host);
    if (endpoint === path) return data(workspace);
    if (endpoint === path + "/operations" || endpoint === path + "/containers") return data([]);
    if (endpoint === path + "/git" && slow) {
      const held = slow;
      slow = undefined;
      return held.then(() => data({ head: "late", status: "", patch: "", truncated: false })).catch(() => {});
    }
    if (refused) return route.fulfill({ status: 409, json: { error: { code: "FIXTURE", message: failure } } });
    if (endpoint === path + "/git") {
      return data({ head: "commit-" + workspace.generation, status: " M tracked", patch: truncated ? "" : "+new", truncated });
    }
    if (endpoint === path + "/inspect") return data({
      id: "container-" + workspace.generation, image_id: "image", state: "running", pid: 12,
      mounts: [], labels: {}, networks: [], env_names: [],
    });
    if (endpoint === path + "/metrics") return data({ cpu_percent: 37, memory_bytes: 17 * 1024 * 1024, memory_limit_bytes: 512 * 1024 * 1024 });
    throw new Error("Unexpected request: " + endpoint);
  });
  const text = value => page.getByText(value, { exact: true });
  const retry = page.getByRole("button", { name: "Retry" });
  let release;
  try {
    await page.goto(origin + path + "/git");
    await text("commit-1").waitFor();
    slow = new Promise(resolve => { release = resolve; });
    const pending = page.waitForRequest(api + path + "/git");
    await page.getByRole("button", { name: "Refresh", exact: true }).click();
    const request = await pending;
    const aborted = page.waitForEvent("requestfailed", { predicate: r => r === request, timeout: 6000 }).then(() => true, () => false);
    refused = true;
    workspace.generation++;
    await text("Generation 2").waitFor();
    expect(await aborted, "Reset kept the previous generation's Git read alive");
    release();
    await page.getByRole("alert").filter({ hasText: failure }).waitFor();
    expect(!await text("commit-1").count(), "Old HEAD survived a failed read of the new generation");
    refused = false;
    truncated = true;
    await retry.click();
    await text("commit-2").waitFor();
    await page.getByText(/Snapshot truncated/).waitFor();
    expect(!await text("No tracked changes in the patch.").count(), "Truncated output was reported as an empty diff");
    truncated = false;
    workspace.generation++;
    await text("commit-3").waitFor({ timeout: 5000 });
    expect(!await text("late").count(), "A stale response replaced the new snapshot");

    await page.goto(origin + path);
    await text("Container metadata").click();
    await text("container-3").waitFor();
    await text("17 MiB").waitFor();
    refused = true;
    workspace.generation++;
    await text("Generation 4").waitFor();
    expect(!await text("container-3").count() && !await text("17 MiB").count(), "Inspector mixed generations");
    await page.getByRole("alert").filter({ hasText: failure }).nth(1).waitFor();
    refused = false;
    await retry.first().click();
    await retry.nth(1).waitFor({ state: "detached" });
    await retry.first().click();
    await text("Container metadata").click();
    await text("container-4").waitFor();
    await text("17 MiB").waitFor();
    refused = true;
    await page.getByRole("alert").filter({ hasText: failure }).nth(1).waitFor({ timeout: 8000 });
    expect(!await text("17 MiB").count(), "A stale sample was labeled live after refresh failed");
  } finally {
    release?.();
    await page.goto("about:blank");
    await page.unroute(pattern);
  }
}
