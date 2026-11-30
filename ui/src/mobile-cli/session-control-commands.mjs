export const models = [
  ["", "跟随 CLI"],
  ["opus", "Opus"],
  ["sonnet", "Sonnet"],
  ["haiku", "Haiku"],
  ["fable", "Fable"],
];
export const efforts = [
  ["", "跟随模型"],
  ...["low", "medium", "high", "xhigh", "max"].map((v) => [v, v]),
];
export const permissions = [
  ["", "跟随 CLI"],
  ["manual", "手动审批"],
  ["acceptEdits", "接受编辑"],
  ["plan", "计划模式"],
  ["auto", "自动审批"],
  ["bypassPermissions", "Bypass · 跳过权限询问"],
];
export const ultracodeModes = [
  ["inherit", "跟随 CLI"],
  ["on", "开启"],
  ["off", "关闭"],
];
export const speeds = [
  ["", "跟随 CLI"],
  ["true", "Fast"],
  ["false", "标准"],
];

const commands = new Map([
  ["/model", ["model", models]],
  ["/effort", ["effort", efforts]],
  ["/fast", ["fast", speeds]],
  ["/permissions", ["permission", permissions]],
]);

// Treat only a complete settings command as local. Paths, examples, and
// ordinary messages mentioning a command still go to the conversation.
export function sessionControlCommand(text) {
  const ultra = /^\/effort[ \t]+ultracode(?:[ \t]+(on|off))?$/.exec(text.trim());
  if (ultra) return { field: "ultracode", value: ultra[1] || "on" };
  const match = /^(\/\w+)(?:[ \t]+([\w-]+))?$/.exec(text.trim());
  const entry = match && commands.get(match[1]);
  if (!entry) return null;
  const [field, options] = entry;
  let value = match[2];
  if (value === undefined) return { field };
  if (field === "fast" && value === "on") value = "true";
  if (field === "fast" && value === "off") value = "false";
  if (field === "permission" && value === "default") value = "manual";
  if (field === "permission" && value === "bypass") value = "bypassPermissions";
  return options.some(([id]) => id === value) ? { field, value } : null;
}
