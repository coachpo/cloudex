// Run with Playwright CLI on a local Cloudex page. The API is intercepted with local fixtures.
async page => {
  const origin = await page.evaluate(() => window.location.origin);
  const base = origin + "/api/v1";
  const resources = { cpu_milli: 10000, memory_bytes: 1e10, disk_bytes: 1e13 };
  const timestamp = "2026-11-25T00:00:00Z";
  const host = {
    id: "fixture", name: "h".repeat(64), status: "online", connection_type: "agent",
    scheduling_state: "enabled", scheduling_version: 1, agent_version: "fixture",
    engine: "fixture", os: "linux", arch: "arm64", healthy: true, reachable: true,
    images: [{ image: "workspace:saved", ready: true }], max_operations: 2, max_operations_target: 2,
    last_seen: timestamp, running_containers: 1, total_containers: 1,
    available: resources, allocatable: resources, reserved: resources,
  };
  const workspace = {
    id: "fixture", name: "w".repeat(64), image: "workspace:saved", repo_url: "https://example.test/repo",
    branch: "b".repeat(128), cpu_milli: 2000, memory_mb: 4096, disk_bytes: 0, assigned_host_id: host.id,
    desired_state: "running", observed_state: "running", paused: false, generation: 1, error: "", updated_at: timestamp,
  };
  const operations = [{
    id: "op", workspace_id: workspace.id, type: "start", status: "succeeded",
    attempts: 1, target_generation: 1, created_at: timestamp,
  }];
  const operationsPath = "/workspaces/fixture/operations";
  const queuedRebuild = { ...operations[0], id: "queued-rebuild", type: "rebuild", status: "queued", attempts: 0, target_generation: 2 };
  const data = {
    "/auth/session": { username: "fixture" },
    "/auth/setup": { required: false },
    "/hosts": [host],
    "/hosts/fixture": host,
    "/hosts/fixture/capacity": host,
    "/hosts/fixture/containers": [],
    "/hosts/fixture/images": [],
    "/hosts/fixture/retained-volumes": [],
    "/workspaces": [workspace],
    "/workspaces/fixture": workspace,
    [operationsPath]: operations,
    "/workspaces/fixture/repository-credential": { configured: false, username: "" },
    "/workspaces/fixture/access": {
      has_public_keys: true, status: "ready", host: "127.0.0.1", bind: "127.0.0.1",
      port: 2222, user: "coder", alias: "fixture", project_path: "/workspace/project",
      ssh_config: "Host fixture", known_hosts: "fixture ssh-ed25519 sample",
    },
    "/workspaces/fixture/git": { head: "head", status: "status\n".repeat(120), patch: "diff --git a/x b/x\n--- a/x\n+++ b/x\n" + "-old\n+new\n".repeat(60), truncated: false },
    "/workspaces/fixture/logs": { text: "line\n".repeat(120), truncated: false },
    "/operations": operations,
    "/operations/summary": { in_flight: 0 },
    "/settings": {
      workspace_image: "workspace:saved", ssh_host: "", ssh_bind: "127.0.0.1", agent_public_address: "",
      codex_config_toml: "", codex_agents_md: "",
    },
    "/settings/ssh-keys": { public_keys: [] },
    "/grants": { grants: [] },
    "/workspaces/fixture/grant-binding": { workspace_id: workspace.id, grant_id: "", binding_revision: 0, readiness: "unbound" },
    "/templates": [{ id: "codex", name: "Codex", image: "workspace:saved", cpu_milli: 2000, memory_mb: 4096 }],
  };
  const check = (condition, message) => {
    if (!condition) throw new Error(message);
  };
  const focused = locator => locator.evaluate(element => element === document.activeElement);
  const contrast = (locator, foreground = "color") => locator.evaluate((element, foreground) => {
    const canvas = document.createElement("canvas");
    canvas.width = canvas.height = 1;
    const context = canvas.getContext("2d", { willReadFrequently: true });
    const luminance = color => {
      context.fillStyle = color;
      context.fillRect(0, 0, 1, 1);
      const linear = Array.from(context.getImageData(0, 0, 1, 1).data, channel => {
        const value = channel / 255;
        return value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4;
      });
      return 0.2126 * linear[0] + 0.7152 * linear[1] + 0.0722 * linear[2];
    };
    const style = getComputedStyle(element);
    const [low, high] = [luminance(style[foreground]), luminance(style.backgroundColor)].sort((a, b) => a - b);
    return (high + 0.05) / (low + 0.05);
  }, foreground);
  await page.setExtraHTTPHeaders({ "accept-language": "en-US,en;q=0.9" });
  const apiPattern = base + "/**";
  const createAttempts = [];
  const operationsError = "Workspace activity fixture failure";
  let failAccess = false;
  let failOperations = false;
  let failWorkspaces = false;
  let setupPosts = 0;
  let concurrentSettings;
  await page.route(apiPattern, route => {
    const request = route.request();
    const path = request.url().slice(base.length);
    if (path === "/hosts/ssh/probe" && request.method() === "POST") {
      return route.fulfill({ json: { data: { host_key: "ssh-ed25519 sample", fingerprint: "SHA256:sample" } } });
    }
    if (path === "/settings/ssh-keys" && request.method() === "PUT") {
      data[path] = request.postDataJSON();
    }
    if (path === "/settings/codex" && ["PUT", "PATCH"].includes(request.method())) {
      const files = request.postDataJSON();
      data["/settings"] = { ...data["/settings"], ...concurrentSettings };
      concurrentSettings = undefined;
      if ("agents_md" in files) data["/settings"].codex_agents_md = files.agents_md;
      if ("config_toml" in files) data["/settings"].codex_config_toml = files.config_toml;
      return route.fulfill({ json: { data: files } });
    }
    if (path === "/settings/access" && ["PUT", "PATCH"].includes(request.method())) {
      const addresses = request.postDataJSON();
      data["/settings"] = { ...data["/settings"], ...concurrentSettings, ...addresses };
      concurrentSettings = undefined;
      return route.fulfill({ json: { data: addresses } });
    }
    if (path === "/workspaces/fixture/access" && failAccess) {
      return route.fulfill({ status: 409, json: { error: { code: "WORKSPACE_BUSY", message: "Access refresh fixture failure" } } });
    }
    if (path === operationsPath && failOperations) {
      return route.fulfill({ status: 409, json: { error: { code: "FIXTURE_FAILURE", message: operationsError } } });
    }
    if (path === "/operations/queued-rebuild/cancel" && request.method() === "POST") {
      const cancelled = { ...queuedRebuild, status: "cancelled" };
      data[operationsPath] = [cancelled, ...operations];
      return route.fulfill({ json: { data: cancelled } });
    }
    if (path === "/workspaces" && request.method() === "GET" && failWorkspaces) {
      return route.fulfill({ status: 409, json: { error: { code: "FIXTURE_FAILURE", message: "Workspace list unavailable" } } });
    }
    if (path === "/auth/setup" && request.method() === "POST") {
      setupPosts++;
      return route.fulfill({ json: { data: data["/auth/session"] } });
    }
    if (path === "/workspaces" && request.method() === "POST") {
      const key = request.headers()["idempotency-key"];
      createAttempts.push({ key, body: request.postDataJSON() });
      if (createAttempts.length === 1) return route.abort();
      if (createAttempts.length === 2) return route.fulfill({ status: 202, json: { data: {} } });
      if (createAttempts[0].key === key) {
        return route.fulfill({ status: 202, json: { data: { workspace_id: workspace.id, operation_id: "create", status: "queued" } } });
      }
      return route.fulfill({ status: 409, json: { error: { code: "CONFLICT", message: "Workspace name is already in use." } } });
    }
    return path in data
      ? route.fulfill({ json: { data: data[path] } })
      : route.fulfill({ status: 404, json: { error: { code: "NOT_FOUND", message: path } } });
  });

  try {
    const layoutPages = [
      ["/workspaces", "a.entry-link"],
      ["/hosts", "a.entry-link"],
      ["/hosts/fixture", "#operation-limit-heading"],
      ["/workspaces/new", "#target-host"],
      ["/workspaces/fixture/logs", "pre.log"],
      ["/workspaces/fixture/git", "pre.log"],
      ["/settings", "#settings-workspace-image"],
    ];
    for (const width of [320, 641, 1100, 1280]) {
      await page.setViewportSize({ width, height: 720 });
      for (const [path, ready] of layoutPages) {
        await page.goto(origin + path);
        await page.locator(ready).first().waitFor();
        const pageWidth = await page.evaluate(() => document.documentElement.scrollWidth);
        check(pageWidth <= width, `${path} overflowed its ${width}px viewport to ${pageWidth}px`);
      }
    }

    await page.goto(origin + "/workspaces");
    await page.getByRole("heading", { name: "Workspaces", exact: true }).waitFor();
    const primaryNav = page.getByRole("navigation", { name: "Main navigation" });
    check(await primaryNav.getByRole("link", { name: "Workspaces" }).getAttribute("aria-current") === "page",
      "The desktop navigation did not identify the current page");
    const skip = page.getByRole("link", { name: "Skip to main content" });
    await page.keyboard.press("Tab");
    check(await focused(skip), "The skip link was not the first keyboard stop");
    await page.keyboard.press("Enter");
    check(await focused(page.getByRole("main")), "The skip link did not focus main content");

    data["/auth/session"] = { username: "Administrator-Long-Fixture" };
    const longUsername = page.getByRole("banner").getByText(data["/auth/session"].username, { exact: true });
    for (const width of [320, 760, 761, 768]) {
      await page.setViewportSize({ width, height: 720 });
      await page.reload();
      await longUsername.waitFor({ state: "attached" });
      check(await longUsername.evaluate(element => element.getBoundingClientRect().width >= 24),
        `The header left no usable room for the signed-in username at ${width}px`);
    }
    data["/auth/session"] = { username: "fixture" };

    await page.setViewportSize({ width: 320, height: 400 });
    await page.goto(origin + "/hosts/fixture");
    await page.getByRole("banner").getByText("fixture", { exact: true }).waitFor();
    const hostTab = primaryNav.getByRole("link", { name: "Hosts", exact: true });
    check(await hostTab.getAttribute("aria-current") === "page" && await primaryNav.evaluate(nav => nav.getBoundingClientRect().bottom === innerHeight),
      "The mobile navigation did not identify the active section at the bottom of the viewport");
    const disable = page.getByRole("button", { name: "Disable host", exact: true });
    await disable.click();
    const dialog = page.getByRole("alertdialog");
    await dialog.waitFor();
    check(await dialog.evaluate(element => element.scrollWidth <= element.clientWidth),
      "A long host name widened the confirmation dialog's contents");
    check(await focused(dialog.getByRole("button", { name: "Keep host" })), "The confirmation did not focus the safe action");
    await page.keyboard.press("Escape");
    await disable.and(page.locator(":focus")).waitFor({ timeout: 5000 });

    const disk = page.getByRole("meter", { name: /^Disk:/ });
    await disk.waitFor();
    const capacityHost = { ...host, allocatable: { ...resources, disk_bytes: 0 }, reserved: { ...resources, disk_bytes: 0 },
      available: { ...resources, disk_bytes: 0 } };
    data["/hosts/fixture/capacity"] = capacityHost;
    await page.reload();
    await page.getByText("Allocatable 0 B", { exact: true }).waitFor();
    check(await disk.count() === 0, "A host with zero disk capacity exposed a meter with no range");
    data["/hosts/fixture/capacity"] = host;

    await page.goto(origin + "/settings");
    await page.getByRole("button", { name: "Save account" }).focus();
    const nextInput = page.getByLabel("Default workspace image", { exact: true });
    await nextInput.waitFor();
    await nextInput.evaluate(element => window.scrollBy(0, element.getBoundingClientRect().top - (innerHeight - 57)));
    await page.keyboard.press("Tab");
    check(await nextInput.evaluate(element => {
      const rail = document.querySelector(".app-nav").getBoundingClientRect();
      return document.activeElement === element && element.getBoundingClientRect().bottom <= rail.top;
    }), "The bottom navigation covered the focused field");
    await page.setViewportSize({ width: 1100, height: 720 });

    await page.goto(origin + "/hosts");
    const add = page.getByRole("button", { name: "Add host", exact: true });
    await add.focus();
    await page.keyboard.press("Enter");
    const enrollment = page.getByRole("heading", { name: "Add host", exact: true });
    await enrollment.waitFor();
    check(await focused(enrollment), "Opening host enrollment did not move focus into the panel");
    await page.keyboard.press("Tab");
    const ssh = page.getByRole("radio", { name: "Direct SSH" });
    const agent = page.getByRole("radio", { name: "Agent", exact: true });
    check(await focused(ssh), "Tab did not reach the selected connection type");
    await page.keyboard.press("ArrowRight");
    check(await focused(agent) && await agent.isChecked(), "Selecting Agent moved focus out of the radio group");
    await page.keyboard.press("ArrowLeft");
    check(await focused(ssh) && await ssh.isChecked(), "ArrowLeft did not switch back to Direct SSH");
    await page.getByLabel("Host name", { exact: true }).fill("Browser fixture");
    await page.locator("#ssh-host-address").fill("example.test:2222");
    const getFingerprint = page.getByRole("button", { name: "Get host fingerprint", exact: true });
    await getFingerprint.click();
    await page.getByText("ssh-ed25519 SHA256:sample", { exact: true }).waitFor();
    await page.getByRole("button", { name: "Check fingerprint again", exact: true }).click();
    check(await focused(getFingerprint), "Resetting fingerprint verification lost focus");
    await page.getByRole("button", { name: "Cancel", exact: true }).click();
    check(await focused(add), "Closing enrollment did not restore trigger focus");

    await page.goto(origin + "/settings");
    const accountSettings = page.getByRole("region", { name: "Account", exact: true });
    const accountMismatch = accountSettings.getByRole("alert").filter({ hasText: "Passwords do not match." });
    const currentPassword = page.getByLabel("Current password", { exact: true });
    check(await currentPassword.evaluate(field => field.form.method === "post"), "The account form permits credentials in the URL");
    await currentPassword.fill("fixture-password");
    await page.getByLabel("New password (optional)", { exact: true }).fill("new-password");
    const accountConfirmation = page.getByLabel("Confirm new password", { exact: true });
    await accountConfirmation.fill("mistyped-password");
    await accountSettings.getByRole("button", { name: "Save account" }).click();
    await accountMismatch.waitFor();
    check(await focused(accountConfirmation) && await accountConfirmation.getAttribute("aria-invalid") === "true",
      "The account form did not focus and identify its invalid confirmation");
    await accountConfirmation.fill("new-password");
    await accountMismatch.waitFor({ state: "hidden" });
    check(await accountConfirmation.getAttribute("aria-invalid") === "false",
      "Correcting the account confirmation left the field invalid");

    const keys = page.getByLabel("Authorized keys", { exact: true });
    await keys.fill("ssh-ed25519 fixture Saved");
    await page.getByRole("button", { name: "Save public keys" }).click();
    const keysSaved = page.getByText("Public keys saved.", { exact: true });
    await keysSaved.waitFor();
    await keys.fill("ssh-ed25519 fixture Draft");
    check(await keysSaved.count() === 0, "An unsaved draft still displayed the public-key save confirmation");

    const codex = page.getByRole("region", { name: "Codex settings", exact: true });
    const agents = codex.getByLabel("AGENTS.md", { exact: true });
    const config = codex.getByLabel("config.toml", { exact: true });
    const settingsBeforeCodex = data["/settings"];
    const agentsDraft = "# Saved in another tab\n";
    const latestAgents = "# Latest server version\n";
    const configDraft = "# Local draft\nmodel = \"fixture\"\n";
    await agents.fill(agentsDraft);
    await config.fill(configDraft);

    data["/settings"] = { ...settingsBeforeCodex, codex_agents_md: agentsDraft, ssh_host: "converged.example.test" };
    await page.locator('#settings-ssh-host[value="converged.example.test"]').waitFor();
    check(await config.inputValue() === configDraft, "Matching a saved Codex file discarded the other file's draft");

    data["/settings"] = { ...settingsBeforeCodex, codex_agents_md: latestAgents, ssh_host: "latest.example.test" };
    await page.locator('#settings-ssh-host[value="latest.example.test"]').waitFor();
    check(await agents.inputValue() === latestAgents, "A saved Codex draft hid a newer server value");
    // Apply the other tab's edit just before this request is committed, too late for a pre-submit GET.
    const concurrentAgents = "# Saved while the request was in flight\n";
    concurrentSettings = { codex_agents_md: concurrentAgents };
    const codexWrite = page.waitForRequest(req => req.url() === base + "/settings/codex" && ["PUT", "PATCH"].includes(req.method()));
    await codex.getByRole("button", { name: "Save Codex settings" }).click();
    const codexRequest = await codexWrite;
    await codex.getByRole("status").filter({ hasText: "Codex settings saved." }).waitFor();
    check(data["/settings"].codex_agents_md === concurrentAgents && await agents.inputValue() === concurrentAgents,
      "Saving a Codex file overwrote another tab's edit made while the request was in flight");
    const codexFiles = codexRequest.postDataJSON();
    check(codexRequest.method() === "PATCH" && !("agents_md" in codexFiles) && codexFiles.config_toml === configDraft,
      "Saving Codex settings did not send only the edited file");
    data["/settings"] = settingsBeforeCodex;

    const addresses = page.getByRole("region", { name: "Access addresses", exact: true });
    const sshHost = addresses.locator("#settings-ssh-host");
    const agentAddress = addresses.locator("#settings-agent-address");
    const saveAddresses = addresses.getByRole("button", { name: "Save addresses", exact: true });
    const sshDraft = "saved.example.test";
    const agentDraft = "local.example.test:8443";
    const latestSSH = "newer.example.test";
    await sshHost.fill(sshDraft);
    await agentAddress.fill(agentDraft);
    data["/settings"] = { ...settingsBeforeCodex, ssh_host: sshDraft, workspace_image: "workspace:converged" };
    await page.locator('#settings-workspace-image[value="workspace:converged"]').waitFor();
    check(await agentAddress.inputValue() === agentDraft, "Matching a saved address discarded the other address's draft");

    data["/settings"] = { ...data["/settings"], ssh_host: latestSSH, workspace_image: "workspace:newer" };
    await page.locator('#settings-workspace-image[value="workspace:newer"]').waitFor();
    check(await sshHost.inputValue() === latestSSH, "A saved access address draft hid a newer server value");
    const concurrentSSH = "concurrent.example.test";
    concurrentSettings = { ssh_host: concurrentSSH };
    const addressesWrite = page.waitForRequest(req => req.url() === base + "/settings/access" && ["PUT", "PATCH"].includes(req.method()));
    await saveAddresses.click();
    const addressesRequest = await addressesWrite;
    await addresses.getByRole("status").filter({ hasText: "Addresses saved." }).waitFor();
    check(data["/settings"].ssh_host === concurrentSSH && await sshHost.inputValue() === concurrentSSH,
      "Saving an access address overwrote another tab's edit made while the request was in flight");
    const submittedAddresses = addressesRequest.postDataJSON();
    check(addressesRequest.method() === "PATCH" && !("ssh_host" in submittedAddresses) && submittedAddresses.agent_public_address === agentDraft,
      "Saving access addresses did not send only the edited address");
    data["/settings"] = settingsBeforeCodex;

    await page.setViewportSize({ width: 320, height: 720 });
    await page.goto(origin + "/workspaces/new");
    await page.getByLabel("Target host", { exact: true }).selectOption(host.id);
    const name = page.getByLabel("Workspace name", { exact: true });
    const create = page.getByRole("button", { name: "Create workspace", exact: true });
    await page.waitForFunction(() => !!document.querySelector("#name")?.value);
    const suggestedName = await name.inputValue();
    const roll = page.getByRole("button", { name: "Generate a random name", exact: true });
    await roll.click();
    const rerolledName = await name.inputValue();
    check([suggestedName, rerolledName].every(value => /^[a-z]+-[a-z]+$/.test(value)) && suggestedName !== rerolledName,
      "The name field did not start with a valid suggestion and change when rerolled");
    check(createAttempts.length === 0, "Generating a workspace name submitted the form");
    const newWorkspaceLayout = await page.evaluate(() => ({ viewport: innerWidth, pageWidth: document.documentElement.scrollWidth }));
    check(newWorkspaceLayout.viewport === 320 && newWorkspaceLayout.pageWidth <= newWorkspaceLayout.viewport,
      "Rerolling the workspace name overflowed a narrow viewport");
    const cores = page.locator("#cores");
    const initialCores = await cores.inputValue();
    const manualName = "manual workspace draft";
    await name.fill(manualName);
    await cores.fill("3");
    check(await name.inputValue() === manualName, "Updating workspace resources overwrote the manually edited name");
    await name.clear();
    await cores.fill(initialCores);
    check(await name.inputValue() === "", "Updating workspace resources repopulated a cleared name");
    await page.setViewportSize({ width: 1100, height: 720 });
    const unicodeName = String.fromCodePoint(0x10400).repeat(64);
    await name.focus();
    await page.keyboard.insertText(unicodeName);
    check(await name.inputValue() === unicodeName, "The workspace name field truncated a valid 64-letter name");
    await page.locator("#url").fill("https://example.test/fixture.git");
    await page.locator("#repo-username").fill("fixture");
    const repositoryToken = page.locator("#repo-token");
    check(await repositoryToken.evaluate(field => field.form.method === "post"), "The workspace creation form permits credentials in the URL");
    await repositoryToken.fill("test-value");
    await name.fill("  Browser fixture  ");
    await create.click();
    await page.locator("form").getByRole("alert").waitFor();
    await name.fill("Browser fixture");
    await create.click();
    await page.getByRole("alert").filter({ hasText: "The control plane did not return a response." }).waitFor();
    check(new URL(page.url()).pathname === "/workspaces/new", "An incomplete creation receipt navigated away from the form");
    await create.click();
    await page.waitForURL(origin + "/workspaces/fixture/access", { timeout: 5000 });
    const [first] = createAttempts;
    const sameRetryKey = !!first?.key && createAttempts.every(attempt => attempt.key === first.key);
    check(createAttempts.length === 3 && sameRetryKey,
      "Retrying a creation with equivalent workspace names used a different idempotency key");
    check(createAttempts.every(({ body }) => body.name === "Browser fixture" && body.repository.credential.token === "test-value"),
      "Workspace creation did not submit the normalized name and repository credential on every attempt");

    await page.getByText("Gateway ready", { exact: true }).waitFor();
    const clipboardContext = page.context();
    const access = data["/workspaces/fixture/access"];
    const sshCopy = [
      { label: "Copy known_hosts entries", value: access.known_hosts },
      { label: "Copy SSH config", value: access.ssh_config },
    ].map(({ label, value }) => {
      const button = page.getByRole("button", { name: label, exact: true });
      return { button, status: button.locator("..").getByRole("status"), value };
    });
    await clipboardContext.grantPermissions(["clipboard-read", "clipboard-write"], { origin });
    try {
      for (const { button, status, value } of sshCopy) {
        await button.click();
        await status.filter({ hasText: /^Copied$/ }).waitFor();
        check(await page.evaluate(() => navigator.clipboard.readText()) === value, "Copied SSH text differs from the displayed entries");
      }
    } finally {
      await clipboardContext.clearPermissions();
    }
    const restoreClipboard = await page.evaluateHandle(() => {
      const writeText = navigator.clipboard.writeText;
      navigator.clipboard.writeText = async () => { throw new DOMException("Fixture write rejected", "NotAllowedError"); };
      return () => { navigator.clipboard.writeText = writeText; };
    });
    try {
      for (const { button, status, value } of sshCopy) {
        await button.click();
        await status.filter({ hasText: "Select the text below to copy it manually." }).waitFor();
        await page.getByText(value, { exact: true }).selectText();
        check(await page.evaluate(() => window.getSelection()?.toString()) === value, "SSH text could not be selected for manual copying");
      }
    } finally {
      await restoreClipboard.evaluate(restore => restore());
      await restoreClipboard.dispose();
    }
    access.known_hosts = "fixture ssh-ed25519 updated";
    access.ssh_config = "Host fresh-fixture";
    data["/workspaces/fixture"] = { ...workspace, generation: 2 };
    await page.getByText(access.known_hosts, { exact: true }).waitFor();
    await page.getByText(access.ssh_config, { exact: true }).waitFor();
    for (const { status } of sshCopy) {
      check((await status.textContent()).trim() === "", "Updated SSH entries still displayed the previous copy result");
    }
    failAccess = true;
    data["/workspaces/fixture"] = { ...workspace, generation: 3 };
    const refreshErrors = page.getByRole("alert").filter({ hasText: "Access refresh fixture failure" });
    await refreshErrors.first().waitFor({ timeout: 5_000 });
    check(await refreshErrors.count() === 1, "A failed Access refresh displayed duplicate alerts");
    failAccess = false;
    await refreshErrors.first().waitFor({ state: "hidden" });
    data["/workspaces/fixture"] = workspace;

    for (const [path, labels] of [
      ["/workspaces/fixture/logs", ["Container logs"]],
      ["/workspaces/fixture/git", ["Working tree", "Git patch"]],
    ]) {
      await page.goto(origin + path);
      for (const label of labels) {
        const output = page.getByRole("region", { name: label, exact: true });
        await output.waitFor();
        if (label === "Git patch") {
          check(await output.textContent() === data["/workspaces/fixture/git"].patch,
            "The highlighted patch changed the API's Git text");
        }
        await output.focus();
        check(await focused(output), `${label} could not receive focus`);
        await page.keyboard.press("PageDown");
        await page.waitForFunction(label => Array.from(document.querySelectorAll("pre")).some(
          element => element.getAttribute("aria-label") === label && element.scrollTop > 0,
        ), label);
      }
    }

    const terminalURL = origin.replace(/^http/, "ws") + "/api/v1/workspaces/fixture/terminal";
    const directHost = { ...host, connection_type: "ssh" };
    data["/hosts/fixture"] = directHost;
    const sockets = [];
    await page.routeWebSocket(terminalURL, socket => {
      sockets.push(socket);
      let shellValue = "";
      socket.onMessage(message => {
        if (!Buffer.isBuffer(message)) return;
        const key = message.toString();
        if (key === "s") shellValue = "persistent shell value";
        socket.send(Buffer.from(`${key === "v" ? shellValue : `shell echoed ${key}`}\r\n`));
      });
    });
    const terminalPage = origin + "/workspaces/fixture/terminal";
    const connected = page.getByText("Connected", { exact: true });
    const terminalInput = page.getByRole("textbox", { name: "Terminal input" });
    const reconnect = page.getByRole("button", { name: "Reconnect" });
    failOperations = true;
    await page.goto(terminalPage);
    const activityAlert = page.getByRole("alert").filter({ hasText: operationsError });
    await activityAlert.waitFor({ timeout: 5000 });
    check(sockets.length === 0, "The terminal dialed before workspace activity was loaded");
    check(await page.getByText("Loading activity…", { exact: true }).count() === 0, "The activity failure still appeared to be loading");
    // Keep scheduled polling paused during Retry so only the user action can recover the query.
    await page.evaluate(() => Object.defineProperty(document, "visibilityState", { configurable: true, value: "hidden" }));
    try {
      failOperations = false;
      await Promise.all([
        page.waitForResponse(response => response.url() === base + operationsPath && response.status() === 200, { timeout: 5000 }),
        activityAlert.getByRole("button", { name: "Retry", exact: true }).press("Enter"),
      ]);
    } finally {
      await page.evaluate(() => Reflect.deleteProperty(document, "visibilityState"));
    }
    await connected.waitFor();
    await activityAlert.waitFor({ state: "hidden" });
    check(sockets.length === 1, "Retry did not open exactly one terminal connection");
    await terminalInput.focus();
    await page.keyboard.press("Shift+Tab");
    check(await focused(reconnect), "Shift+Tab skipped the control immediately before the terminal");

    // Queuing and cancelling must leave the same shell in place.
    const terminalRows = page.locator(".xterm-rows");
    await terminalInput.press("s");
    await terminalRows.getByText("shell echoed s", { exact: true }).waitFor();
    const failedRefresh = page.waitForResponse(response => response.url() === base + operationsPath && response.status() === 409);
    failOperations = true;
    await (await failedRefresh).finished();
    await terminalInput.press("r");
    await terminalRows.getByText("shell echoed r", { exact: true }).waitFor();
    check(sockets.length === 1 && await connected.isVisible(), "A failed refresh interrupted the active terminal");
    failOperations = false;
    data[operationsPath] = [queuedRebuild, ...operations];
    const queued = page.getByText(/Lifecycle operation: Rebuild · Queued/);
    await queued.waitFor();
    check(await connected.isVisible(), "An undispatched rebuild closed the active terminal");
    check(await reconnect.isDisabled(), "Reconnect was available while the rebuild was queued");
    await terminalInput.press("q");
    await terminalRows.getByText("shell echoed q", { exact: true }).waitFor();

    data["/hosts/fixture"] = { ...directHost, healthy: false, status: "degraded" };
    await page.getByText(/Degraded\. Showing the last reported workspace state\./).waitFor();
    check(await connected.isVisible(), "An SSH inventory failure closed the active terminal");
    check(await reconnect.isDisabled(), "Reconnect was available during SSH inventory failure");
    await terminalInput.focus();
    await page.keyboard.press("Shift+Tab");
    check(await focused(reconnect), "Shift+Tab could not leave the terminal during SSH inventory failure");
    await page.keyboard.press("Enter");
    await terminalInput.press("x");
    await page.locator(".xterm-rows").getByText("shell echoed x", { exact: true }).waitFor();
    check(sockets.length === 1, "Input during SSH inventory failure used a new WebSocket");
    const cancelStatus = await page.evaluate(async () => (await fetch("/api/v1/operations/queued-rebuild/cancel", { method: "POST" })).status);
    check(cancelStatus === 200, "The queued rebuild cancellation failed");
    await queued.waitFor({ state: "hidden" });
    await terminalInput.press("v");
    await terminalRows.getByText("persistent shell value", { exact: true }).waitFor();
    check(sockets.length === 1, "Queuing and cancelling opened a different shell");

    await sockets[0].close({ code: 1000 });
    await page.getByText("Disconnected", { exact: true }).waitFor();
    await page.goto(terminalPage);
    await page.getByText("The terminal is unavailable until the host is ready.").waitFor();
    check(sockets.length === 1, "A new terminal opened while SSH inventory was degraded");

    data["/hosts/fixture"] = directHost;
    await connected.waitFor();
    check(sockets.length === 2, "A new terminal stayed blocked after the Host recovered");
    data["/workspaces/fixture"] = { ...workspace, generation: 2 };
    await page.getByText("Generation 2", { exact: true }).waitFor();
    await connected.waitFor();
    check(sockets.length === 3, "The terminal did not reconnect to the new container generation");

    // Hold the real xterm chunk so admission changes before the async import resolves.
    let releaseChunk;
    let markHeld;
    const heldChunk = new Promise(resolve => { markHeld = resolve; });
    const waitForChunkRelease = new Promise(resolve => { releaseChunk = resolve; });
    const chunkPattern = origin + "/_next/static/chunks/**/*.js";
    const holdTerminalChunk = async route => {
      if (route.request().method() !== "GET") return route.fallback();
      const response = await route.fetch({ maxRedirects: 0 });
      if (response.status() >= 300 && response.status() < 400) {
        await route.abort();
        throw new Error("Unexpected UI chunk redirect");
      }
      if ((await response.text()).includes("xterm-rows")) {
        markHeld(route.request().url());
        await waitForChunkRelease;
      }
      await route.fulfill({ response });
    };
    await page.route(chunkPattern, holdTerminalChunk);
    let chunkTimeout;
    try {
      await page.goto(terminalPage);
      const chunk = await Promise.race([heldChunk, new Promise((_, reject) => {
        chunkTimeout = setTimeout(() => reject(new Error("Timed out waiting for the xterm chunk")), 10000);
      })]);
      data["/hosts/fixture"] = { ...directHost, healthy: false, status: "degraded" };
      await page.getByText(/Degraded\. Showing the last reported workspace state\./).waitFor();
      const chunkDelivered = page.waitForResponse(chunk);
      releaseChunk();
      await (await chunkDelivered).finished();
      await page.waitForFunction(url => performance.getEntriesByName(url).some(entry => entry.responseEnd > 0), chunk);
      await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
      check(sockets.length === 3, "The terminal dialed after the host degraded during xterm loading");
      data["/hosts/fixture"] = directHost;
      await connected.waitFor();
      check(sockets.length === 4, "The terminal did not dial once the host became ready again");
    } finally {
      clearTimeout(chunkTimeout);
      releaseChunk();
      await page.unroute(chunkPattern, holdTerminalChunk);
    }

    data[operationsPath] = [{ ...queuedRebuild, attempts: 1 }, ...operations];
    await page.getByText("The terminal is unavailable until the workspace operation finishes.").waitFor();
    check(await connected.count() === 0, "A previously dispatched rebuild left the old terminal mounted");
    data[operationsPath] = operations;
    await connected.waitFor();
    check(sockets.length === 5, "The terminal did not reconnect once the dispatched operation finished");
    data["/hosts/fixture"] = { ...directHost, scheduling_state: "disabled" };
    await page.getByText("The terminal is unavailable until the host is ready.").waitFor();
    check(await connected.count() === 0, "Disabling the host left the terminal mounted");
    data["/workspaces/fixture"] = workspace;
    data["/hosts/fixture"] = host;
    data[operationsPath] = operations;

    // Next streams the matched workspace route and renders its not-found boundary after headers are sent.
    for (const [path, status] of [["/unknown", 404], ["/workspaces/fixture/unknown", 200]]) {
      const response = await page.goto(origin + path);
      await page.getByRole("heading", { name: "Page not found" }).waitFor();
      check(response?.status() === status, `${path} changed its HTTP ${status} response`);
      check(await page.getByRole("main").count() === 1, `${path} did not render one main landmark`);
    }

    await page.setViewportSize({ width: 320, height: 720 });
    await page.goto(origin + "/workspaces");
    const all = page.getByRole("group", { name: "Filter by state" }).getByRole("button", { name: "All", exact: true });
    await all.focus();
    check(await all.evaluate(button => parseFloat(getComputedStyle(button).outlineOffset) < 0),
      "The filter focus outline extends outside the scroll container");

    const gitURL = base + "/workspaces/fixture/git";
    let releaseGit;
    const waitForGit = new Promise(resolve => { releaseGit = resolve; });
    const delayGit = async route => {
      await waitForGit;
      await route.fulfill({ json: { data: data["/workspaces/fixture/git"] } }).catch(() => {});
    };
    await page.route(gitURL, delayGit);
    try {
      const requested = page.waitForRequest(gitURL);
      await page.goto(origin + "/workspaces/fixture/git");
      await requested;
      const aborted = page.waitForEvent("requestfailed", { predicate: request => request.url() === gitURL, timeout: 5000 });
      await page.getByRole("link", { name: "Logs", exact: true }).click();
      await aborted;
    } finally {
      releaseGit();
      await page.unroute(gitURL, delayGit);
    }

    failWorkspaces = true;
    await page.goto(origin + "/workspaces");
    const listError = page.getByRole("alert").filter({ hasText: "Workspace list unavailable" });
    await listError.waitFor();
    data["/workspaces"] = [];
    failWorkspaces = false;
    await listError.getByRole("button", { name: "Retry" }).click();
    await page.getByText("No workspaces yet.", { exact: true }).waitFor();
    check(await listError.count() === 0, "A successful retry kept the previous list error visible");
    data["/workspaces"] = [workspace];

    await page.goto("about:blank");
    let releaseSettings;
    let recoverSettings = false;
    const waitForSettings = new Promise(resolve => { releaseSettings = resolve; });
    const settingsURL = base + "/settings";
    const delaySettings = async route => {
      await waitForSettings;
      if (recoverSettings) return route.fallback();
      return route.fulfill({ status: 409, json: { error: { code: "FIXTURE_FAILURE", message: "Settings unavailable" } } });
    };
    await page.route(settingsURL, delaySettings);
    try {
      await page.goto(origin + "/settings");
      const defaults = page.getByRole("region", { name: "Workspace defaults" });
      const defaultsLink = page.getByRole("navigation", { name: "Settings sections" }).getByRole("link", { name: "Workspace defaults" });
      await defaults.getByRole("status").filter({ hasText: "Loading" }).waitFor();
      releaseSettings();
      const settingsError = page.getByRole("alert").filter({ hasText: "Settings unavailable" });
      await settingsError.waitFor();
      await defaultsLink.waitFor({ state: "detached" });
      check(await defaults.count() === 0, "A failed settings read left an empty defaults section");
      recoverSettings = true;
      await settingsError.getByRole("button", { name: "Retry" }).click();
      await defaults.getByLabel("Default workspace image").waitFor();
      await defaultsLink.waitFor();
    } finally {
      releaseSettings();
      await page.unroute(settingsURL, delaySettings);
    }

    await page.emulateMedia({ reducedMotion: "reduce" });
    await page.goto(origin + "/login");
    check(await page.locator("#password").evaluate(field => field.form.method === "post"), "The login form permits credentials in the URL");
    const themeRatios = [];
    for (const [system, selection, color] of [
      ["light", "System", "rgb(244, 244, 242)"], ["dark", "System", "rgb(17, 17, 16)"],
      ["dark", "Light", "rgb(244, 244, 242)"], ["light", "Dark", "rgb(17, 17, 16)"],
    ]) {
      await page.emulateMedia({ colorScheme: system });
      const themeTrigger = page.getByRole("button", { name: /^Theme \(/ });
      await themeTrigger.click();
      await page.getByRole("menuitemradio", { name: selection }).click();
      await page.reload();
      check(await page.locator("body").evaluate(body => getComputedStyle(body).backgroundColor) === color,
        `${selection} theme did not render correctly with a ${system} system preference`);
      check(await page.evaluate(() => document.documentElement.scrollHeight === innerHeight),
        "The mobile login reserved space for the absent bottom navigation");

      await themeTrigger.press("ArrowDown");
      await page.getByRole("menuitemradio", { name: /system/i }).and(page.locator(":focus")).waitFor();
      await page.keyboard.press("ArrowDown");
      const focusedTheme = page.getByRole("menuitemradio", { name: "Light", exact: true }).and(page.locator(":focus-visible"));
      await focusedTheme.waitFor();
      check(await focusedTheme.evaluate(item => {
        const style = getComputedStyle(item);
        return style.outlineStyle === "solid" && parseFloat(style.outlineOffset) < 0;
      }) && await contrast(focusedTheme, "outlineColor") >= 3,
      `The theme menu had no contrasting, unclipped keyboard focus indicator in ${selection}/${system}`);
      await page.keyboard.press("Escape");

      await page.goto(origin + "/workspaces/fixture/settings");
      check(await page.locator("#repo-credential-token").evaluate(field => field.form.method === "post"),
        "The repository settings form permits credentials in the URL");
      const remove = page.getByRole("button", { name: "Delete workspace", exact: true });
      await remove.click();
      const confirm = page.getByRole("alertdialog").getByRole("button", { name: "Delete workspace", exact: true });
      const normalContrast = await contrast(confirm);
      await confirm.hover();
      const hoverContrast = await contrast(confirm);
      check(normalContrast >= 4.5 && hoverContrast >= 4.5,
        `${selection} theme with ${system} system preference had delete button contrast ${normalContrast.toFixed(2)} / ${hoverContrast.toFixed(2)}`);
      themeRatios.push(`${selection}/${system} ${normalContrast.toFixed(2)}/${hoverContrast.toFixed(2)}`);
      await page.keyboard.press("Escape");
      await page.goto(origin + "/login");
    }

    data["/auth/setup"] = { required: true };
    await page.reload();
    await page.getByRole("textbox", { name: "Username" }).fill("fixture");
    await page.getByLabel("Password", { exact: true }).fill("fixture-password");
    const confirmation = page.locator("#confirmation");
    await confirmation.fill("mistyped-password");
    await page.getByRole("button", { name: "Create administrator" }).click();
    const setupMismatch = page.getByRole("alert").filter({ hasText: "Passwords do not match." });
    await setupMismatch.waitFor();
    check(await focused(confirmation) && await confirmation.getAttribute("aria-invalid") === "true" && setupPosts === 0,
      "Invalid setup confirmation was not focused, marked invalid and kept local");
    await confirmation.fill("fixture-password");
    await setupMismatch.waitFor({ state: "hidden" });
    check(await confirmation.getAttribute("aria-invalid") === "false", "Correcting setup confirmation left the field invalid");

    await page.emulateMedia({ forcedColors: "active" });
    await page.keyboard.press("Shift+Tab");
    const password = page.getByLabel("Password", { exact: true });
    check(await password.evaluate(input => input === document.activeElement && getComputedStyle(input).outlineStyle === "solid"),
      "The password field lost its keyboard focus indicator in forced colors");
    await page.emulateMedia({ forcedColors: null });
    await page.getByRole("button", { name: "Create administrator" }).click();
    await page.waitForURL(origin + "/workspaces");
    await page.locator("a.entry-link").first().waitFor();
    check(setupPosts === 1, "The corrected administrator setup was not submitted exactly once");
    return {
      newWorkspace: { suggestedName, rerolledName, manualName, clearPreserved: true, sameRetryKey, ...newWorkspaceLayout },
      sshCopy: sshCopy.map(({ value }) => value),
      deleteConfirmationContrast: themeRatios,
    };
  } finally {
    // Stop the dashboard's background queries before removing the API fixtures.
    await page.goto("about:blank");
    await page.unroute(apiPattern);
    await page.emulateMedia({ colorScheme: null, reducedMotion: null, forcedColors: null });
  }
}
