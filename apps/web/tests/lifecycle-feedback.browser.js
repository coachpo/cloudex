// Run with Playwright against the local console using synthetic lifecycle responses.
async page => {
  const origin = await page.evaluate(() => window.location.origin);
  const api = origin + "/api/v1";
  const pattern = api + "/**";
  const path = "/workspaces/fixture";
  const timestamp = "2026-12-10T00:00:00Z";
  const workspace = {
    id: "fixture", name: "Fixture Workspace", image: "workspace:saved", branch: "main", cpu_milli: 500, memory_mb: 512,
    assigned_host_id: "host", desired_state: "running", observed_state: "running", paused: false, generation: 1, error: "", updated_at: timestamp,
  };
  const host = { id: "host", name: "Fixture Host", status: "online", reachable: true, healthy: true, scheduling_state: "enabled" };
  const missingImage = 'workspace image "workspace:saved" not found on Host "Fixture Host"; build or load it there first';
  const rejected = "Fixture Rebuild submission was rejected.";
  const oldError = "An unrelated lifecycle operation failed.";
  const operation = (id, type, status, error = "") => ({
    id, workspace_id: workspace.id, type, status, error, target_generation: 2,
    attempts: status === "queued" ? 0 : 1, created_at: timestamp, finished_at: status === "queued" ? null : timestamp,
  });
  let history = [operation("earlier", "reset", "failed", oldError)];
  let next;
  const accept = (id, type) => { next = operation(id, type, "queued"); };
  const finish = (status, error) => { history[0] = operation(history[0].id, history[0].type, status, error); };

  await page.setExtraHTTPHeaders({ "accept-language": "en-US,en;q=0.9" });
  await page.route(pattern, route => {
    const request = route.request();
    const endpoint = request.url().slice(api.length);
    const data = (value, status = 200) => route.fulfill({ status, json: { data: value } });
    if (endpoint === "/auth/session") return data({ username: "fixture" });
    if (endpoint === "/auth/setup") return data({ required: false });
    if (endpoint === path) return data(workspace);
    if (endpoint === "/hosts/host") return data(host);
    if (endpoint === "/grants") return data({ grants: [] });
    if (endpoint === path + "/grant-binding") return data({ workspace_id: workspace.id, grant_id: "", binding_revision: 0, readiness: "unbound" });
    if (endpoint === path + "/repository-credential") return data({ configured: false, username: "" });
    if (endpoint === path + "/access") return data({ has_public_keys: false, status: "ready", host: "127.0.0.1", bind: "127.0.0.1",
      alias: "fixture", user: "coder", project_path: "/workspace/project" });
    if (endpoint === path + "/operations") return data(history);
    if (endpoint.startsWith("/operations/") && request.method() === "GET") {
      const current = history.find(entry => endpoint === "/operations/" + entry.id);
      if (current) return data(current);
    }
    if (request.method() === "POST" && (endpoint === path + "/reset" || endpoint === path + "/rebuild")) {
      if (!next) return route.fulfill({ status: 409, json: { error: { code: "FIXTURE_REJECTED", message: rejected } } });
      if (endpoint !== path + "/" + next.type) throw new Error(`Unexpected operation endpoint: ${endpoint}`);
      history = [next, ...history];
      next = undefined;
      return data({ workspace_id: workspace.id, operation_id: history[0].id, status: "queued" }, 202);
    }
    return data([]);
  });

  const alert = message => page.getByRole("alert").filter({ hasText: message });
  const dialog = page.getByRole("alertdialog");
  const trigger = action => page.getByRole("button", { name: action, exact: true });
  const submit = async action => {
    await trigger(action).click();
    await dialog.getByRole("button", { name: action, exact: true }).click();
  };
  const queued = page.getByText(/Lifecycle operation:.*Queued/);
  const waitForFailure = async (label, route) => {
    const failure = alert(missingImage);
    await failure.waitFor({ timeout: 5000 });
    await failure.getByText(`${label} failed.`, { exact: true }).waitFor();
    await page.getByText("Running", { exact: true }).waitFor();
    if (new URL(page.url()).pathname !== route) throw new Error(`${label} failure moved away from its originating page`);
    if (await alert(oldError).count()) throw new Error("An unrelated failure was announced");
  };

  try {
    const settings = path + "/settings";
    await page.goto(origin + settings);
    accept("first-reset", "reset");
    await submit("Reset project");
    await queued.waitFor();
    if (await alert(oldError).count()) throw new Error("A historical failure was announced while Reset was queued");
    finish("failed", missingImage);
    history.unshift(operation("later-unrelated", "stop", "failed", oldError));
    await waitForFailure("Reset project", settings);

    accept("successful-rebuild", "rebuild");
    await submit("Rebuild");
    await queued.waitFor();
    await alert(missingImage).waitFor({ state: "hidden" });
    finish("succeeded");
    await queued.waitFor({ state: "hidden" });
    if (await alert(missingImage).count()) throw new Error("Successful Rebuild announced an earlier Reset failure");

    const access = path + "/access";
    await page.goto(origin + access);
    await submit("Rebuild");
    await alert(rejected).waitFor();
    accept("rebuild", "rebuild");
    await submit("Rebuild");
    await queued.waitFor();
    await alert(rejected).waitFor({ state: "hidden" });
    finish("failed", missingImage);
    await waitForFailure("Rebuild", access);
  } finally {
    await page.unroute(pattern);
  }
}
