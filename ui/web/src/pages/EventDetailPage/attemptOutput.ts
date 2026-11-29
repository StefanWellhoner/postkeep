/** Quote attempt output and tight-truncate long values (PK-91 / PR 49). */
export function formatAttemptOutput(
  text: string,
  alreadyTruncated: boolean,
): string {
  const chars = Array.from(text);
  const limit = 40;
  let shown = text;
  let clipped = false;
  if (chars.length > limit) {
    shown = `${chars.slice(0, 20).join("")}…${chars.slice(-12).join("")}`;
    clipped = true;
  }
  const suffix = alreadyTruncated || clipped ? " (truncated)" : "";
  return `output: "${shown}"${suffix}`;
}
