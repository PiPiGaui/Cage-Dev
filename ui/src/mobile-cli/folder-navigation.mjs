export function parentLocation(location, directory) {
  if (!location) return null;
  if (directory === ".") return location.parent ?? null;
  const last = directory.lastIndexOf("/");
  return { root: location.id, path: last < 0 ? "." : directory.slice(0, last) };
}
