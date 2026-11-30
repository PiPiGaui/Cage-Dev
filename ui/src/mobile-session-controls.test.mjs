import assert from "node:assert/strict";
import test from "node:test";
import { sessionControlCommand } from "./mobile-cli/session-control-commands.mjs";

test("standalone settings commands open the matching control", () => {
  for (const [command, field] of Object.entries({
    "/effort": "effort",
    "/model": "model",
    "/fast": "fast",
    "/permissions": "permission",
  })) {
    assert.deepEqual(sessionControlCommand(command), { field });
  }
});

test("recognized arguments preselect a supported setting", () => {
  for (const [text, field, value] of [
    [" /effort  high ", "effort", "high"],
    ["/model sonnet", "model", "sonnet"],
    ["/fast on", "fast", "true"],
    ["/fast off", "fast", "false"],
    ["/permissions acceptEdits", "permission", "acceptEdits"],
    ["/permissions default", "permission", "manual"],
    ["/permissions bypass", "permission", "bypassPermissions"],
    ["/permissions bypassPermissions", "permission", "bypassPermissions"],
    ["/effort ultracode", "ultracode", "on"],
    ["/effort ultracode on", "ultracode", "on"],
    ["/effort ultracode off", "ultracode", "off"],
  ]) {
    assert.deepEqual(sessionControlCommand(text), { field, value });
  }
});

test("paths, explanations, code blocks, and multiline prompts remain messages", () => {
  for (const text of [
    "/effort/high",
    "解释 /effort",
    "/effort 是什么",
    "/fast please explain",
    "/effort\nhigh",
    "`/fast`",
    "/effort ultra",
    "/effort ultracode off later",
    "/usr/bin/env",
    "//model",
    "/effortful",
  ]) {
    assert.equal(sessionControlCommand(text), null);
  }
});
