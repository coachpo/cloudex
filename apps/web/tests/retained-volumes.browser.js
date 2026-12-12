// Run with Playwright against the local console using synthetic Host and volume data.
async page => {
  const origin = await page.evaluate(() => window.location.origin);
  const base = origin + "/api/v1";
  const pattern = base + "/**";
  const inventory = "/hosts/local/retained-volumes";
  const workspace = { workspace_id: "old-workspace", workspace_name: "Archived repo", deleted_at: "2026-01-02T03:04:05Z",
    reserved_disk_bytes: 0, cleanup_can_cancel: false };
  const duplicate = { ...workspace, workspace_id: "same-name-different-workspace" };
  let duplicateVisible = false;
  const resources = { cpu_milli: 2000, memory_bytes: 1 << 30, disk_bytes: 0 };
  const host = { id: "local", name: "Local Host", status: "offline", connection_type: "agent", scheduling_state: "enabled",
    scheduling_version: 1, max_operations: 2, max_operations_target: 2, healthy: false, reachable: false,
    images: [], running_containers: 0, total_containers: 0, allocatable: resources, reserved: resources, available: resources };
  const keys = [];
  const cancellations = [];
  let state = "empty";
  let canCancel = false;
  let operationID;

  await page.setExtraHTTPHeaders({ "accept-language": "en-US,en;q=0.9" });
  await page.setViewportSize({ width: 320, height: 680 });
  await page.route(pattern, route => {
    const request = route.request();
    const path = request.url().slice(base.length);
    const data = (value, status = 200) => route.fulfill({ status, json: { data: value } });
    if (path === "/auth/session") return data({ username: "fixture" });
    if (path === "/settings") return data({ workspace_image: "workspace:fixture", ssh_host: "", ssh_bind: "",
      agent_public_address: "", codex_config_toml: "", codex_agents_md: "" });
    if (path === "/hosts/local" || path === "/hosts/local/capacity") return data(host);
    if (path === inventory) {
      const rows = duplicateVisible ? [duplicate] : [];
      if (state !== "empty") rows.push(state === "retained" ? workspace : {
        ...workspace, cleanup_operation_id: operationID, cleanup_status: state, cleanup_can_cancel: canCancel,
        ...(state === "failed" ? { cleanup_error: "The project volume is in use." } : {}),
      });
      return data(rows);
    }
    if (path === inventory + "/old-workspace/purge" && request.method() === "POST") {
      if (request.postDataJSON().confirm !== workspace.workspace_id) throw new Error("Cleanup did not confirm the workspace ID");
      keys.push(request.headers()["idempotency-key"]);
      if (keys.length === 1) return route.abort();
      operationID = keys.length === 2 ? "cleanup" : keys.length === 3 ? "retry" : "final-cleanup";
      state = "queued";
      canCancel = true;
      if (keys.length === 2) return route.abort();
      return data({ workspace_id: workspace.workspace_id, operation_id: operationID, status: "queued" }, 202);
    }
    if (path.startsWith("/operations/") && path.endsWith("/cancel") && request.method() === "POST") {
      if (path !== `/operations/${operationID}/cancel` || request.postData() !== null) throw new Error("Cancelled the wrong operation");
      cancellations.push(operationID);
      if (cancellations.length === 1) {
        canCancel = false;
        return route.fulfill({ status: 409, json: { error: { code: "WORKSPACE_BUSY", message: "Operation was already dispatched." } } });
      }
      if (cancellations.length === 3) {
        state = "cancelled";
        canCancel = false;
      }
      return route.abort();
    }
    return data([]);
  });

  try {
    const initialInventory = page.waitForResponse(response => response.url() === base + inventory && response.request().method() === "GET");
    await page.goto(origin + "/hosts/local");
    const section = page.getByRole("region", { name: "Retained workspace volumes" });
    const { data: initialRows } = await (await initialInventory).json();
    if (initialRows.length || await section.count()) throw new Error("An empty inventory should not be rendered");
    // A queued Workspace deletion can finish while this page is already open.
    state = "retained";
    await section.getByText("Archived repo", { exact: true }).waitFor({ timeout: 8000 });

    const trigger = section.getByRole("button", { name: /Purge volumes for Archived repo.*old-workspace/ });
    const cancelCleanup = section.getByRole("button", { name: /Cancel cleanup for Archived repo.*old-workspace/ });
    const dialog = page.getByRole("alertdialog");
    const keep = dialog.getByRole("button", { name: "Keep volumes" });
    const confirm = dialog.getByRole("button", { name: "Purge volumes", exact: true });
    await section.getByText("Disk reservation: 0 B", { exact: false }).waitFor();
    await trigger.click();
    await keep.and(page.locator(":focus")).waitFor();
    await page.keyboard.press("Escape");
    await trigger.and(page.locator(":focus")).waitFor();
    if (keys.length) throw new Error("Dismissed confirmation sent a request");
    await trigger.click();
    await confirm.click();
    await section.getByRole("alert").filter({ hasText: "could not confirm the cleanup request" }).waitFor();
    await trigger.click();
    await confirm.click();
    await section.getByText("Queued", { exact: true }).waitFor();
    if (!keys[0] || keys.length !== 2 || keys[0] !== keys[1]) throw new Error("Cleanup retry changed the idempotency key");
    if (await trigger.getAttribute("aria-disabled") !== "true") throw new Error("Queued cleanup still allowed another request");
    await cancelCleanup.click();
    await section.getByRole("alert").filter({ hasText: "Cleanup can no longer be cancelled." }).waitFor();
    await cancelCleanup.waitFor({ state: "detached" });
    await section.getByText("Queued", { exact: true }).waitFor();
    state = "failed";
    await section.getByText("The project volume is in use.").waitFor();
    if (await section.getByRole("alert").count()) throw new Error("Known operation state still showed an unconfirmed request");
    await trigger.click();
    await confirm.click();
    await section.getByText("Queued", { exact: true }).waitFor();
    if (!keys[2] || keys.length !== 3 || keys[2] === keys[1]) throw new Error("Retry replayed a known failed cleanup");
    if (await page.evaluate(() => document.documentElement.scrollWidth) !== 320) throw new Error("Retained volumes overflow a narrow viewport");
    await cancelCleanup.click();
    await section.getByRole("alert").filter({ hasText: "could not confirm the cancellation" }).waitFor();
    await cancelCleanup.click();
    await section.getByText("Cancelled", { exact: true }).waitFor();
    await trigger.and(page.locator(":focus")).waitFor();
    await section.getByText("Disk reservation: 0 B", { exact: false }).waitFor();
    if (await section.getByRole("alert").count()) throw new Error("Confirmed cancellation still showed an unconfirmed request");
    if (cancellations.join(",") !== "cleanup,retry,retry") throw new Error(`Unexpected cancellation requests: ${cancellations}`);
    duplicateVisible = true;
    await section.getByRole("button", { name: /Purge volumes for Archived repo.*same-name-different-workspace/ }).waitFor();
    const history = section.getByRole("link", { name: workspace.workspace_id, exact: true });
    if (await history.getAttribute("href") !== "/workspaces/" + workspace.workspace_id) throw new Error("Wrong history link");
    await trigger.click();
    await dialog.getByText(workspace.workspace_id, { exact: true }).waitFor();
    if (await dialog.getByText(duplicate.workspace_id).count()) throw new Error("Wrong Workspace in confirmation");
    await confirm.click();
    await section.getByText("Queued", { exact: true }).waitFor();
    if (keys.length !== 4 || keys[3] === keys[2]) throw new Error("Purge replayed a cancelled cleanup");
    state = "empty";
    await section.getByRole("status").filter({ hasText: "Volumes for Archived repo were purged." }).filter({ hasText: workspace.workspace_id }).waitFor();
    if (await trigger.count()) throw new Error("Completed cleanup still showed the archived workspace");
    await section.getByText(duplicate.workspace_id, { exact: true }).waitFor();
  } finally {
    await page.unroute(pattern);
  }
}
