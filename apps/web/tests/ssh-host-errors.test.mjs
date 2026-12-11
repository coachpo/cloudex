import assert from "node:assert/strict";
import test from "node:test";
import { localizeProblem, localizeSSHMessage } from "../lib/i18n.ts";

test("SSH host registration and host status show the specific failure in the selected language", () => {
  const login = "SSH login failed. Check the username, authentication method, and credentials.";
  const docker = "Cannot access Docker over SSH. Check the remote Docker CLI, daemon, and socket permissions.";
  const bridge = "Cannot prepare the Workspace bridge. Check its name, driver, and Docker permissions.";
  const translated = [login, docker, bridge].map(original => {
    const status = localizeSSHMessage("zh-CN", original);
    assert.match(status, /\p{Script=Han}/u);
    assert.equal(localizeProblem("zh-CN", "SSH_CONNECTION_FAILED", original), status);
    assert.equal(localizeSSHMessage("en", original), original);
    return status;
  });
  assert.equal(new Set(translated).size, 3);
  assert.match(localizeSSHMessage("zh-CN", "SSH host key has changed"), /指纹|密钥/);
});

test("an Agent Host that cannot reach Docker shows the reason in the selected language", () => {
  const original = "The Host Agent cannot access Docker. Check the Docker daemon and the socket mounted into the Agent.";
  assert.match(localizeSSHMessage("zh-CN", original), /\p{Script=Han}/u);
  assert.equal(localizeSSHMessage("en", original), original);
});

test("authorization and provider failures from the control plane show in the selected language", () => {
  const failures = {
    grant_exists: "This identity already has a grant for this registration and workspace.",
    binding_conflict: "The binding or target grant changed. Reload the binding and try again.",
    no_compatible_models: "The grant's directory has no model compatible with Codex 0.172.0.",
    upstream_unavailable: "The selected grant could not complete the catalog step.",
    rate_limited: "The selected grant could not complete the catalog step.",
    authorization_rejected: "The selected grant could not complete the route step.",
  };
  for (const [code, original] of Object.entries(failures)) {
    assert.match(localizeProblem("zh-CN", code, original), /\p{Script=Han}/u, code);
    assert.equal(localizeProblem("en", code, original), original, code);
  }
});
