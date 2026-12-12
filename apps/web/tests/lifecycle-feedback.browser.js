// Run with Playwright against the local console using synthetic lifecycle responses.
async page => {
  const origin = await page.evaluate(() => window.location.origin);
  const api = origin + "/api/v1";
  const pattern = api + "/**";
  const path = "/workspaces/fixture";
  const timestamp = "2026-12-10T00:00:00Z";
  const workspace = {
    id: "fixture", name: "Fixture Workspace", image: "workspace:saved", branch: "main", repo_url: "", cpu_milli: 500, memory_mb: 512, disk_bytes: 0,
    assigned_host_id: "host", desired_state: "running", observed_state: "running", paused: false, generation: 1, error: "", updated_at: timestamp,
  };
  const host = { id: "host", name: "Fixture Host", status: "online", reachable: true, healthy: true, scheduling_state: "enabled" };
  const missingImage = 'workspace image "workspace:saved" not found on Host "Fixture Host"; build or load it there first';
  const rejected = "Fixture Rebuild submission was rejected.";
  const oldError = "An unrelated lifecycle operation failed.";
  const startError = "Docker could not read the stopped container.";
  const stopError = "Docker did not confirm the stop.";
  const unverifiedStart = "verify started container: SSH was not ready";
  const stoppedOutsideControl = "Container stopped outside the control plane.";
  const sshFailure = "The workspace SSH daemon is not responding.";
  const rebuildKeys = [];
  const operation = (id, type, status, error = "") => ({
    id, workspace_id: workspace.id, type, status, error, target_generation: 2,
    attempts: status === "queued" ? 0 : 1, created_at: timestamp, finished_at: status === "queued" ? null : timestamp,
  });
  let history = [operation("earlier", "reset", "failed", oldError)];
  let next;
  let accessState;
  let accessError;
  let accessReads = 0;
  let malformedRebuild;
  let deleted = false;
  let deleteBody;
  let startRequests = 0;
  let holdOperations = false;
  const heldOperations = [];
  let workspaceReads = 0;
  const missingWorkspace = "Fixture Workspace was not found.";
  const unknownPath = "/workspaces/unknown-fixture";
  const deletedPath = "/workspaces/deleted-fixture";
  const historyUnavailable = "Fixture operation history is unavailable.";
  let deletedHistoryFails = true;
  let workspaceReadFails = false;
  const accept = (id, type) => { next = operation(id, type, "queued"); };
  const finish = (status, error) => { history[0] = operation(history[0].id, history[0].type, status, error); };

  await page.clock.install();
  await page.setExtraHTTPHeaders({ "accept-language": "en-US,en;q=0.9" });
  await page.route(pattern, route => {
    const request = route.request();
    const endpoint = request.url().slice(api.length);
    const data = (value, status = 200) => route.fulfill({ status, json: { data: value } });
    const notFound = () => route.fulfill({ status: 404, json: { error: { code: "NOT_FOUND", message: missingWorkspace } } });
    if (endpoint === "/auth/session") return data({ username: "fixture" });
    if (endpoint === "/auth/setup") return data({ required: false });
    if (endpoint === unknownPath || endpoint === deletedPath) return notFound();
    if (endpoint === deletedPath + "/operations") {
      if (deletedHistoryFails) return route.fulfill({ status: 503, json: { error: { code: "FIXTURE_UNAVAILABLE", message: historyUnavailable } } });
      return data([{ ...operation("deleted-elsewhere", "delete", "succeeded"), workspace_id: "deleted-fixture" }]);
    }
    if (endpoint === path && request.method() === "DELETE") {
      if (next?.type !== "delete") throw new Error("Unexpected Delete request");
      deleteBody = request.postDataJSON();
      history = [next, ...history];
      next = undefined;
      return data({ workspace_id: workspace.id, operation_id: history[0].id, status: "queued" }, 202);
    }
    if (endpoint === path) {
      workspaceReads++;
      if (workspaceReadFails) return route.fulfill({ status: 503, json: { error: { code: "FIXTURE_UNAVAILABLE", message: "Fixture read failed." } } });
      return deleted ? notFound() : data(workspace);
    }
    // The API keeps the operation history of a deleted Workspace and refuses its other resources.
    if (deleted && endpoint.startsWith(path + "/") && endpoint !== path + "/operations") return notFound();
    if (endpoint === "/hosts/host") return data(host);
    if (endpoint === "/grants") return data({ grants: [] });
    if (endpoint === path + "/grant-binding") return data({ workspace_id: workspace.id, grant_id: "", binding_revision: 0, readiness: "unbound" });
    if (endpoint === path + "/repository-credential") return data({ configured: false, username: "" });
    if (endpoint === path + "/inspect") return data({ id: "fixture-container", name: "Fixture Workspace", image: workspace.image,
      image_id: "fixture-image", image_digests: [], state: workspace.observed_state, pid: 1, exit_code: 0,
      started_at: timestamp, finished_at: "", mounts: [], networks: [], env_names: [], labels: {} });
    if (endpoint === path + "/metrics") return data({ cpu_percent: 0, memory_bytes: 0, memory_limit_bytes: 512 * 1024 * 1024 });
    if (endpoint === path + "/access") {
      accessReads++;
      if (accessError) return route.fulfill({ status: 409, json: { error: { code: "FIXTURE_ACCESS_ERROR", message: accessError } } });
      return data({ has_public_keys: false, host: "127.0.0.1", bind: "127.0.0.1", alias: "fixture", user: "coder",
        project_path: "/workspace/project", ...(accessState ?? { status: workspace.observed_state === "running" ? "ready" : "stopped" }) });
    }
    if (endpoint === path + "/operations") {
      if (holdOperations) return void heldOperations.push(route);
      return data(history);
    }
    if (endpoint.startsWith("/operations/") && request.method() === "GET") {
      const current = history.find(entry => endpoint === "/operations/" + entry.id);
      if (current) return data(current);
    }
    if (request.method() === "POST" && endpoint === path + "/start") startRequests++;
    if (request.method() === "POST" && ["start", "stop", "rebuild", "reset"].some(kind => endpoint === path + "/" + kind)) {
      if (endpoint === path + "/rebuild" && (malformedRebuild || rebuildKeys.length === 1)) {
        rebuildKeys.push(request.headers()["idempotency-key"]);
        if (malformedRebuild) {
          malformedRebuild = false;
          return data({}, 202);
        }
      }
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
    if (action !== "Start") await dialog.getByRole("button", { name: action, exact: true }).click();
  };
  const queued = page.getByText(/Lifecycle operation:.*Queued/);
  const workspaceState = state => page.getByRole("heading", { level: 1 }).getByText(state, { exact: true });
  const waitForFailure = async (label, route, detail, state) => {
    const failure = alert(detail);
    await failure.waitFor({ timeout: 5000 });
    await failure.getByText(`${label} failed.`, { exact: true }).waitFor();
    await workspaceState(state).waitFor();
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
    await waitForFailure("Reset project", settings, missingImage, "Running");

    accept("successful-rebuild", "rebuild");
    await submit("Rebuild");
    await queued.waitFor();
    await alert(missingImage).waitFor({ state: "hidden" });
    finish("succeeded");
    await queued.waitFor({ state: "hidden" });
    if (await alert(missingImage).count()) throw new Error("Successful Rebuild announced an earlier Reset failure");

    const access = path + "/access";
    await page.goto(origin + access);
    const sshReady = page.getByText("Gateway ready", { exact: true });
    const waitForAccess = (timeout = 5_000) => page.waitForRequest(request => request.url() === api + access && request.method() === "GET", { timeout });
    await sshReady.waitFor();
    await page.clock.pauseAt(await page.evaluate(() => Date.now() + 500));
    try {
      const readyReads = accessReads;
      await page.clock.runFor(28_000);
      if (accessReads !== readyReads) throw new Error("Ready Access polled before its 30-second interval");
      accessState = { status: "ready", alias: "refreshed-fixture" };
      await Promise.all([waitForAccess(), page.clock.runFor(3_000)]);
    } finally {
      await page.clock.resume();
    }
    await page.getByText("refreshed-fixture", { exact: true }).waitFor({ timeout: 5_000 });

    Object.assign(host, { connection_type: "ssh", status: "degraded", healthy: false });
    accessState = { status: "ready", alias: "still-connected-fixture" };
    await page.clock.fastForward(5_000);
    await page.getByText("still-connected-fixture", { exact: true }).waitFor({ timeout: 5_000 });
    Object.assign(host, { status: "offline", reachable: false });
    accessState = { status: "unavailable", message: sshFailure };
    await page.clock.fastForward(5_000);
    await page.getByText("Unavailable", { exact: true }).waitFor({ timeout: 5_000 });
    Object.assign(host, { status: "online", reachable: true, healthy: true });
    accessState = undefined;
    await page.clock.fastForward(5_000);
    await sshReady.waitFor({ timeout: 5_000 });

    // Keep the cache younger than the shared 1.5-second stale time across both client navigations.
    const whenReady = await page.evaluate(() => Date.now());
    await page.clock.setFixedTime(whenReady);
    try {
      const views = page.getByRole("navigation", { name: "Workspace views" });
      await views.getByRole("link", { name: "Overview" }).click();
      await page.waitForURL(origin + path);
      await page.getByRole("heading", { name: "Container inspector" }).waitFor();
      accessState = { status: "ready", alias: "reentered-fixture" };
      await Promise.all([waitForAccess(), views.getByRole("link", { name: "Access" }).click()]);
      await page.getByText("reentered-fixture", { exact: true }).waitFor({ timeout: 5_000 });
    } finally {
      await page.clock.setSystemTime(whenReady);
    }

    history.unshift(operation("external-rebuild", "rebuild", "queued"));
    accessState = { status: "applying" };
    await page.getByText("Applying", { exact: true }).waitFor({ timeout: 5_000 });
    history[0] = { ...history[0], status: "cancelled", finished_at: timestamp };
    accessState = undefined;
    await waitForAccess(2_750);
    await sshReady.waitFor({ timeout: 5_000 });

    accessError = "Fixture Access recheck failed.";
    const recheckFailure = alert(accessError);
    workspace.generation++;
    await recheckFailure.waitFor({ timeout: 5_000 });
    accessError = undefined;
    await page.clock.fastForward(3_500);
    await recheckFailure.waitFor({ state: "hidden", timeout: 5_000 });
    workspace.generation--;

    malformedRebuild = true;
    await submit("Rebuild");
    const invalidReceipt = alert("The control plane did not return a response.");
    await invalidReceipt.waitFor({ timeout: 5000 });
    accept("recovered-rebuild", "rebuild");
    await invalidReceipt.getByRole("button", { name: "Retry", exact: true }).click();
    await queued.waitFor();
    if (rebuildKeys.length !== 2 || !rebuildKeys[0] || rebuildKeys[0] !== rebuildKeys[1]) {
      throw new Error("Retrying an incomplete operation receipt did not reuse the original idempotency key");
    }
    finish("succeeded");
    await queued.waitFor({ state: "hidden" });

    await submit("Rebuild");
    await alert(rejected).waitFor();
    accept("rebuild", "rebuild");
    await submit("Rebuild");
    await queued.waitFor();
    await alert(rejected).waitFor({ state: "hidden" });
    finish("failed", missingImage);
    await waitForFailure("Rebuild", access, missingImage, "Running");

    workspace.observed_state = workspace.desired_state = "stopped";
    await workspaceState("Stopped").waitFor();
    accept("failed-start", "start");
    await submit("Start");
    await queued.waitFor();
    await alert(missingImage).waitFor({ state: "hidden" });
    finish("failed", startError);
    history.unshift(operation("unrelated-start", "start", "failed", oldError));
    await waitForFailure("Start", access, startError, "Stopped");

    accept("retried-start", "start");
    await submit("Start");
    await queued.waitFor();
    await alert(startError).waitFor({ state: "hidden" });
    workspace.observed_state = workspace.desired_state = "running";
    finish("succeeded");
    await queued.waitFor({ state: "hidden" });
    await workspaceState("Running").waitFor();
    if (await alert(startError).count()) throw new Error("Successful Start announced the earlier Start failure");

    accept("failed-stop", "stop");
    await submit("Stop");
    await queued.waitFor();
    workspace.desired_state = "stopped";
    finish("failed", stopError);
    history.unshift(operation("unrelated-stop", "stop", "failed", oldError));
    await waitForFailure("Stop", access, stopError, "Running");

    accept("retried-stop", "stop");
    await submit("Stop");
    await queued.waitFor();
    await alert(stopError).waitFor({ state: "hidden" });
    workspace.observed_state = "stopped";
    finish("succeeded");
    await queued.waitFor({ state: "hidden" });
    await workspaceState("Stopped").waitFor();
    if (await alert(stopError).count()) throw new Error("Successful Stop announced the earlier Stop failure");

    const terminal = path + "/terminal";
    await page.goto(origin + terminal);
    accept("unverified-start", "start");
    await submit("Start");
    await queued.waitFor();
    workspace.observed_state = "error";
    workspace.desired_state = "running";
    workspace.error = unverifiedStart;
    finish("failed", unverifiedStart);
    await queued.waitFor({ state: "hidden" });
    await page.getByRole("status").filter({ hasText: unverifiedStart }).waitFor();
    if (await page.getByText(unverifiedStart).count() !== 1) throw new Error("Unverified Start duplicated the Workspace error");

    workspace.observed_state = "stopped";
    workspace.error = stoppedOutsideControl;
    await page.getByRole("status").filter({ hasText: stoppedOutsideControl }).waitFor();
    await waitForFailure("Start", terminal, unverifiedStart, "Stopped");

    workspace.error = "";
    await page.goto(origin + access);
    const ssh = page.getByRole("region", { name: "Connect Codex Desktop" });
    const sshRetry = ssh.getByRole("button", { name: "Retry", exact: true });
    const startFailure = page.getByText("Start failed.", { exact: true });
    const retrySSH = async (beforeRetry = () => {}, {
      status = 200, press = () => sshRetry.press("Enter", { timeout: 5000 }),
    } = {}) => {
      // Stop the normal polling timer so only the retry control can cause this read.
      await page.clock.pauseAt(await page.evaluate(() => Date.now() + 1000));
      try {
        beforeRetry();
        const [request] = await Promise.all([
          page.waitForRequest(request => request.url() === api + path + "/access" && request.method() === "GET", { timeout: 5000 }),
          press(),
        ]);
        const received = (await request.response())?.status();
        if (received !== status) throw new Error(`Retry expected SSH access HTTP ${status}, received ${received}`);
      } finally {
        await page.clock.resume();
      }
    };
    const expectOneStartReason = async stage => {
      const count = await page.getByText(unverifiedStart).count();
      if (count !== 1) throw new Error(`Expected one Start reason on Access (${stage}), found ${count}`);
    };
    accept("access-unverified-start", "start");
    await submit("Start");
    await queued.waitFor();
    finish("failed", unverifiedStart);
    await waitForFailure("Start", access, unverifiedStart, "Stopped");

    accessState = { status: "unavailable", message: unverifiedStart };
    await ssh.getByText("Unavailable", { exact: true }).waitFor();
    await expectOneStartReason("Access refreshed before Workspace");
    await sshRetry.waitFor();

    workspace.observed_state = "error";
    workspace.error = unverifiedStart;
    await page.getByRole("status").filter({ hasText: unverifiedStart }).waitFor();
    await expectOneStartReason("both sources agree");
    await retrySSH();

    const httpFailure = ssh.getByRole("alert").filter({ hasText: unverifiedStart });
    const expectRetryFocus = async transition => {
      const focused = await sshRetry.evaluate(button => button === document.activeElement ? "Retry" : document.activeElement?.tagName);
      if (focused !== "Retry") throw new Error(`SSH Retry lost focus after ${transition}: focused ${focused}`);
    };
    // Neither Enter below should refocus the button before dispatching the key.
    const press = () => page.keyboard.press("Enter");
    await sshRetry.focus();
    await retrySSH(() => { accessError = unverifiedStart; }, { status: 409, press });
    await httpFailure.waitFor();
    if (await page.getByText(unverifiedStart).count() !== 2) throw new Error("The independent 409 was not reported alongside the Workspace reason");
    await expectRetryFocus("200 → 409");

    await retrySSH(() => { accessError = undefined; }, { press });
    await httpFailure.waitFor({ state: "hidden" });
    await ssh.getByText("Unavailable", { exact: true }).waitFor();
    await expectOneStartReason("Retry restored the same unavailable response");
    await expectRetryFocus("409 → 200");

    workspace.observed_state = "stopped";
    workspace.error = stoppedOutsideControl;
    await page.getByRole("status").filter({ hasText: stoppedOutsideControl }).waitFor();
    await startFailure.waitFor();
    await expectOneStartReason("Access still holds the old Workspace reason");

    accessState = { status: "unavailable", message: sshFailure };
    await ssh.getByRole("alert").filter({ hasText: sshFailure }).waitFor();
    await page.getByRole("status").filter({ hasText: stoppedOutsideControl }).waitFor();
    await expectOneStartReason("SSH reports a different reason");

    accessError = unverifiedStart;
    await httpFailure.waitFor();
    await startFailure.waitFor();
    await retrySSH(() => {
      accessError = undefined;
      accessState = { status: "stopped" };
    });
    await httpFailure.waitFor({ state: "hidden" });
    await expectOneStartReason("Retry recovered the independent SSH error");

    accessState = { status: "unavailable", message: unverifiedStart };
    await page.reload();
    await httpFailure.waitFor();
    if (await startFailure.count()) throw new Error("An old Start was reported after reloading Access");

    await retrySSH(() => { accessState = { status: "stopped" }; });
    await ssh.getByText("Workspace stopped", { exact: true }).waitFor();
    accept("access-unverified-start-reversed", "start");
    await submit("Start");
    await queued.waitFor();
    workspace.observed_state = "error";
    workspace.error = unverifiedStart;
    accessState = { status: "unavailable", message: unverifiedStart };
    await page.getByRole("status").filter({ hasText: unverifiedStart }).waitFor();
    await ssh.getByText("Unavailable", { exact: true }).waitFor();
    await queued.waitFor();
    await expectOneStartReason("Workspace and Access refreshed before the operation list");
    if (await startFailure.count()) throw new Error("Start was reported failed before the operation result arrived");
    await sshRetry.waitFor();
    finish("failed", unverifiedStart);
    await queued.waitFor({ state: "hidden" });
    await expectOneStartReason("after the delayed operation result arrived");

    // Until the page reads the queued operation, another click must not submit the action again.
    workspace.observed_state = workspace.desired_state = "stopped";
    workspace.error = "";
    accessState = undefined;
    await page.goto(origin + access);
    await workspaceState("Stopped").waitFor();
    const focusedAction = () => page.evaluate(() => document.activeElement?.closest("button")?.textContent ?? document.activeElement?.tagName);
    const startsBefore = startRequests;
    accept("held-start", "start");
    holdOperations = true;
    await Promise.all([
      page.waitForResponse(response => response.url() === api + path + "/start" && response.status() === 202),
      trigger("Start").click(),
    ]);
    await trigger("Start").click({ force: true });
    await page.waitForTimeout(300);
    if (startRequests !== startsBefore + 1) throw new Error(`Start was submitted ${startRequests - startsBefore} times`);
    holdOperations = false;
    for (const held of heldOperations.splice(0)) await held.fulfill({ status: 200, json: { data: history } });
    await queued.waitFor();
    if (await alert(rejected).count()) throw new Error("A repeated Start was refused as busy");

    // Start and Stop replace each other. Focus moves to the action that took the place of the focused one.
    workspace.observed_state = workspace.desired_state = "running";
    finish("succeeded");
    await trigger("Stop").waitFor();
    if (await focusedAction() !== "Stop") throw new Error("Focus was lost after Start: " + await focusedAction());
    // Stop is available only once the operation list no longer reports the Start as active.
    await queued.waitFor({ state: "hidden" });
    await page.locator("button[aria-disabled=false]").filter({ hasText: /^Stop$/ }).waitFor();
    await page.keyboard.press("Enter");
    await dialog.waitFor();
    accept("keyboard-stop", "stop");
    await dialog.getByRole("button", { name: "Stop", exact: true }).focus();
    await page.keyboard.press("Enter");
    await queued.waitFor();
    if (await focusedAction() !== "Stop") throw new Error("Focus did not return to Stop after the dialog: " + await focusedAction());
    workspace.observed_state = workspace.desired_state = "stopped";
    finish("succeeded");
    await trigger("Start").waitFor();
    await page.waitForFunction(() => document.activeElement !== document.body);
    if (await focusedAction() !== "Start") throw new Error("Focus was lost after Stop: " + await focusedAction());
    // Another client starts the Workspace. The action that received focus is replaced again.
    workspace.observed_state = workspace.desired_state = "running";
    await trigger("Stop").waitFor();
    await page.waitForFunction(() => document.activeElement !== document.body, null, { timeout: 5000 });
    if (await focusedAction() !== "Stop") throw new Error("Focus was lost after the second replacement: " + await focusedAction());
    workspace.observed_state = workspace.desired_state = "stopped";

    await page.goto(origin + settings);
    const deleteAction = "Delete workspace";
    const expectDeleteBody = purge => {
      const sent = JSON.stringify(deleteBody);
      if (sent !== JSON.stringify({ confirm: workspace.id, purge })) throw new Error("Delete sent " + sent);
    };
    // The Workspace read can return 404 before the operation list reports the completed Delete.
    await page.evaluate(missing => {
      window.missingAlerts = 0;
      new MutationObserver(() => {
        if ([...document.querySelectorAll("[role=alert]")].some(alert => alert.textContent.includes(missing))) window.missingAlerts++;
      }).observe(document.body, { subtree: true, childList: true, characterData: true });
    }, missingWorkspace);
    accept("deleted-in-page", "delete");
    await submit(deleteAction);
    await queued.waitFor();
    expectDeleteBody(false);
    history[0] = operation("deleted-in-page", "delete", "running");
    deleted = true;
    await page.waitForURL(origin + "/workspaces", { timeout: 5000 });
    if (await page.evaluate(() => window.missingAlerts)) throw new Error("The deleted Workspace was announced as a failed request");

    // Changing view or reloading loses the in-page receipt. The page must still settle when the Delete completes.
    deleted = false;
    finish("succeeded");
    await page.goto(origin + settings);
    accept("deleted-after-reload", "delete");
    await trigger(deleteAction).click();
    await dialog.getByRole("checkbox", { name: "Permanently delete project files and SSH host keys" }).check();
    await dialog.getByRole("button", { name: deleteAction, exact: true }).click();
    await queued.waitFor();
    expectDeleteBody(true);
    workspace.observed_state = "deleting";
    await page.goto(origin + access);
    await workspaceState("Deleting").waitFor();
    history[0] = operation("deleted-after-reload", "delete", "succeeded");
    deleted = true;
    await page.getByText("Workspace deleted.", { exact: true }).waitFor({ timeout: 5000 });
    if (await trigger("Rebuild").count() || await page.getByText(/Lifecycle operation:/).count()) {
      throw new Error("The deleted Workspace kept its lifecycle controls");
    }
    if (await alert(missingWorkspace).count()) throw new Error("The deleted Workspace was announced as a failed request");
    const reads = workspaceReads;
    await page.clock.fastForward(10_000);
    await page.waitForTimeout(500);
    if (workspaceReads !== reads) throw new Error("The page kept polling the deleted Workspace");
    // A later failed read, such as after the connection drops, must not bring back the deleted record.
    workspaceReadFails = true;
    const failedRead = page.waitForResponse(response => response.url() === api + path && response.status() === 503);
    await page.evaluate(() => document.dispatchEvent(new Event("visibilitychange", { bubbles: true })));
    await failedRead;
    await page.waitForTimeout(1500);
    if (await trigger("Rebuild").count()) throw new Error("A failed read brought back the deleted Workspace");
    await page.getByText("Workspace deleted.", { exact: true }).waitFor();
    workspaceReadFails = false;

    await page.goto(origin + unknownPath);
    await page.getByRole("heading", { level: 1, name: "Page not found" }).waitFor({ timeout: 5000 });
    await page.getByRole("link", { name: "Return to workspaces" }).waitFor();

    // Without the operation history the page cannot tell a deleted Workspace from an unknown ID.
    await page.goto(origin + deletedPath);
    const historyFailure = alert(historyUnavailable);
    await historyFailure.waitFor({ timeout: 5000 });
    if (await page.getByText("Page not found").count()) throw new Error("A failed history read was reported as an unknown Workspace");
    deletedHistoryFails = false;
    await historyFailure.getByRole("button", { name: "Retry" }).click();
    await page.getByText("Workspace deleted.", { exact: true }).waitFor({ timeout: 5000 });
  } finally {
    await page.unroute(pattern);
  }
}
