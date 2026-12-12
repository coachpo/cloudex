// Playwright with intercepted requests only. No OAuth, credentials, or running container.
async page => {
  const origin = await page.evaluate(() => location.origin);
  const api = origin + "/api/v1";
  const pattern = api + "/**";
  const host = { id: "host", name: "Fixture", scheduling_state: "enabled", status: "online", healthy: true, reachable: true,
    images: [{ image: "fixture", ready: true }], available: { cpu_milli: 2000, memory_bytes: 2 ** 30, disk_bytes: 0 } };
  const workspace = { id: "created", name: "project", branch: "main", image: "fixture", repo_url: "", assigned_host_id: host.id,
    cpu_milli: 500, memory_mb: 512, disk_bytes: 0, generation: 0, observed_state: "creating", desired_state: "running" };
  const codex = { id: "a", channel: "codex", status: "active", display_name: "Account", subject: "user",
    upstream_user_id: "alice", upstream_workspace_id: "team" };
  const chat = { id: "b", channel: "chatgpt", status: "active", display_name: "Account", subject: "user", client_id: "registration" };
  const grants = [codex, chat, { ...chat, id: "c", client_id: "other", status: "missing_scope" },
    { ...codex, id: "d", subject: "other", upstream_user_id: "bob" }];
  const writes = [];
  let listUnavailable = true;
  const expect = (condition, message) => { if (!condition) throw new Error(message); };
  await page.setExtraHTTPHeaders({ "accept-language": "en-US" });
  await page.setViewportSize({ width: 320, height: 720 });
  await page.route(pattern, route => {
    const req = route.request();
    const path = req.url().slice(api.length);
    const data = (data, status = 200) => route.fulfill({ status, json: { data } });
    const fail = (code, message) => route.fulfill({ status: 409, json: { error: { code, message } } });
    if (req.method() !== "GET") {
      expect(path === "/workspaces" && req.method() === "POST", "Binding was not part of Create");
      writes.push({ body: req.postDataJSON(), key: req.headers()["idempotency-key"] });
      if (writes.length === 1) return fail("FIXTURE", "Placement unavailable");
      if (writes.length === 2) return fail("grant_unavailable", "The selected grant is unavailable.");
      if (writes.length === 3) {
        chat.status = "disconnected";
        return route.abort();
      }
      if (!req.postDataJSON().repository.credential?.token) {
        return route.fulfill({ status: 400, json: { error: { code: "INVALID_REQUEST", message: "Repository token required" } } });
      }
      return data({ workspace_id: workspace.id, operation_id: "create", status: "queued" }, 202);
    }
    if (path === "/auth/session") return data({ username: "fixture" });
    if (path === "/hosts") return data([host]);
    if (path === "/hosts/host") return data(host);
    if (path === "/templates") return data([{ id: "codex", name: "Codex", image: "fixture", cpu_milli: 500, memory_mb: 512 }]);
    if (path === "/grants") return listUnavailable ? fail("FIXTURE", "Grant list unavailable") : data({ grants });
    if (path === "/workspaces/created") return data(workspace);
    if (path === "/workspaces/created/access") return data({ status: "applying", has_public_keys: false, bind: "127.0.0.1" });
    if (path === "/workspaces/created/operations") return data([]);
    if (path === "/workspaces/created/grant-binding") return data({
      workspace_id: workspace.id, grant_id: chat.id, binding_revision: 1, readiness: "unavailable",
    });
    throw new Error("Unexpected read: " + path);
  });
  try {
    await page.goto(origin + "/workspaces/new");
    const create = page.getByRole("button", { name: "Create workspace", exact: true });
    const choice = page.getByLabel("Choose authorization", { exact: true });
    const listError = page.getByRole("alert").filter({ hasText: "Grant list unavailable" });
    await listError.waitFor({ timeout: 5000 });
    await page.locator("#name").fill(workspace.name);
    await page.locator("#target-host").selectOption(host.id);
    await create.click();
    await page.getByText(/Placement unavailable/).waitFor();
    expect(!("grant_id" in writes[0].body), "Unavailable list prevented unbound creation or selected a grant");
    listUnavailable = false;
    await listError.getByRole("button", { name: "Retry" }).click();
    expect(await choice.inputValue() === "", "A grant was selected automatically");
    expect(await choice.locator('[value="c"]').isDisabled(), "A grant without permission was selectable");
    expect(await choice.locator('[value="d"]').textContent() !== await choice.locator('[value="a"]').textContent(),
      "Different users in the same workspace had indistinguishable labels");
    await choice.selectOption({ label: "Account · Codex · alice · team" });
    await create.click();
    await page.getByText(/The selected grant is unavailable/).waitFor();
    expect(await choice.inputValue() === "a" && writes[1].body.grant_id === "a", "Rejection lost the selected authorization");
    await choice.selectOption({ label: "Account · ChatGPT · registration" });
    await page.locator("#url").fill("https://example.test/project");
    await page.locator("#repo-username").fill("fixture");
    const token = page.locator("#repo-token");
    await token.fill("synthetic");
    await create.click();
    await page.getByText(/The control plane did not return a response/).waitFor();
    await choice.locator('[value="b"]:disabled').waitFor({ state: "attached", timeout: 8000 });
    expect(await choice.inputValue() === "b", "A lost receipt silently cleared the selection");
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), "Grant selector overflowed the page");
    await page.locator("#name").fill("changed");
    await create.click();
    await page.getByRole("alert").filter({ hasText: "Restore the original" }).waitFor();
    expect(writes.length === 3, "A different workspace was submitted with a disconnected grant");
    await page.locator("#name").fill(workspace.name);
    await token.clear();
    await create.click();
    await page.getByText(/Repository token required/).waitFor();
    await token.fill("synthetic");
    expect(await create.isEnabled(), "A validation error disabled recovery of the original receipt");
    await create.click();
    await page.waitForURL(origin + "/workspaces/created/access");
    await page.getByRole("region", { name: "Codex gateway" }).getByText("Unavailable", { exact: true }).waitFor();
    expect(writes.length === 5 && writes.every(write => write.key) && new Set(writes.slice(0, 3).map(write => write.key)).size === 3,
      "Grant changes did not use distinct request identities");
    expect(writes[2].body.grant_id === "b" && writes[2].key === writes[3].key && JSON.stringify(writes[2]) === JSON.stringify(writes[4]),
      "Lost receipt retry changed the grant, body or idempotency key");
  } finally {
    await page.goto("about:blank");
    await page.unroute(pattern);
  }
}
