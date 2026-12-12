import assert from "node:assert/strict";
import test from "node:test";
import { api, APIError, cancelOperation, mutationOutcomeUnknown, noResponseMessage, readSettings, settingsQuery, submitWorkspaceOperation } from "../lib/api.ts";

test("a non-envelope success response reports a control-plane error", async (t) => {
  t.mock.method(globalThis, "fetch", async () => Response.json("unexpected response"));
  await assert.rejects(api("/settings"), {
    name: "Error",
    message: noResponseMessage,
    status: 200,
  });
});

test("a success envelope with a null or scalar payload reports a control-plane error", async (t) => {
  let data;
  t.mock.method(globalThis, "fetch", async () => Response.json({ data }));
  for (data of [null, "unexpected response", 7, false]) {
    await assert.rejects(api("/settings"), {
      message: noResponseMessage,
      status: 200,
    });
  }
});

test("management responses preserve objects, arrays, and explicit empty acknowledgements", async (t) => {
  const responses = [Response.json({ data: { username: "admin" } }), Response.json({ data: [] }), new Response(null, { status: 204 })];
  t.mock.method(globalThis, "fetch", async () => responses.shift());
  assert.deepEqual(await api("/auth/session"), { username: "admin" });
  assert.deepEqual(await api("/hosts"), []);
  assert.equal(await api("/grants/example", { method: "DELETE" }), undefined);
});

test("the settings query rejects malformed records and can recover on the next read", async (t) => {
  const valid = {
    workspace_image: "workspace:fixture", ssh_host: "", ssh_bind: "127.0.0.1", agent_public_address: "",
    codex_config_toml: 'model = "fixture"\n', codex_agents_md: "# Fixture\n",
  };
  let data;
  const { signal } = new AbortController();
  t.mock.method(globalThis, "fetch", async () => Response.json({ data }));
  for (data of [[], {}, { ...valid, workspace_image: 12 }, { ...valid, ssh_host: null },
    { ...valid, codex_config_toml: null }, { ...valid, codex_agents_md: undefined }]) {
    await assert.rejects(settingsQuery.queryFn({ signal }), { message: noResponseMessage, status: 200 });
    await assert.rejects(readSettings(), { message: noResponseMessage, status: 200 });
  }
  data = valid;
  assert.deepEqual(await settingsQuery.queryFn({ signal }), valid);
});

test("an API rejection preserves its HTTP status and problem code", async (t) => {
  t.mock.method(globalThis, "fetch", async () => Response.json({
    error: { message: "Sign in to continue.", code: "UNAUTHORIZED" },
  }, { status: 401 }));
  await assert.rejects(api("/auth/session"), {
    message: "Sign in to continue.",
    status: 401,
    code: "UNAUTHORIZED",
  });
  await assert.rejects(api("/auth/session"), APIError);
});

test("workspace operations require a complete receipt for the requested workspace", async (t) => {
  const receipt = { workspace_id: "fixture", operation_id: "operation", status: "queued" };
  let response;
  t.mock.method(globalThis, "fetch", async () => response);
  for (const data of [{}, { ...receipt, workspace_id: "" }, { ...receipt, workspace_id: "other" },
    { ...receipt, operation_id: 17 }, { ...receipt, status: "unknown" }, undefined]) {
    response = data === undefined ? new Response(null, { status: 204 }) : Response.json({ data }, { status: 202 });
    await assert.rejects(submitWorkspaceOperation("/workspaces/fixture/rebuild", "POST", {}, "key", "fixture"),
      error => error.message === noResponseMessage && mutationOutcomeUnknown(error));
  }
  response = Response.json({ data: receipt }, { status: 202 });
  assert.deepEqual(await submitWorkspaceOperation("/workspaces/fixture/rebuild", "POST", {}, "key", "fixture"), receipt);
  response = Response.json({ data: { ...receipt, status: "succeeded" } }, { status: 202 });
  assert.equal((await submitWorkspaceOperation("/workspaces", "POST", {}, "key")).status, "succeeded");
});

test("cancellation requires the requested operation's cancelled receipt", async (t) => {
  let response;
  t.mock.method(globalThis, "fetch", async () => response);
  for (const data of [{}, { id: "another", status: "cancelled" }, { id: "op", status: "queued" }, undefined]) {
    response = data === undefined ? new Response(null, { status: 204 }) : Response.json({ data });
    await assert.rejects(cancelOperation("op"), error => mutationOutcomeUnknown(error) && error.message === noResponseMessage);
  }
  const data = { id: "op", status: "cancelled" };
  response = Response.json({ data });
  assert.deepEqual(await cancelOperation("op"), data);
});

test("a lost connection reports the control-plane message, and a cancelled read stays cancelled", async (t) => {
  t.mock.method(globalThis, "fetch", async (_, init) => {
    if (init?.signal?.aborted) throw new DOMException("The operation was aborted.", "AbortError");
    throw new TypeError("Failed to fetch");
  });
  const lost = await api("/workspaces").catch(error => error);
  assert.ok(lost instanceof APIError);
  assert.equal(lost.message, noResponseMessage);
  assert.equal(lost.status, 0);
  assert.ok(mutationOutcomeUnknown(lost), "a request without a reply may still have been applied");
  const controller = new AbortController();
  controller.abort();
  await assert.rejects(api("/workspaces", { signal: controller.signal }), { name: "AbortError" });
});
