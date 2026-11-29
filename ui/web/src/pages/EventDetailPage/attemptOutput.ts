/** Quote attempt output and tight-truncate long values (PK-91 / PR 49). */
export function formatAttemptOutput(
  text: string,
  alreadyTruncated: boolean,
): string {
  const limit = 40;
  let shown = text;
  let clipped = false;
  if (text.length > limit) {
    shown = `${text.slice(0, 20)}…${text.slice(-12)}`;
    clipped = true;
  }
  const suffix = alreadyTruncated || clipped ? " (truncated)" : "";
  return `output: "${shown}"${suffix}`;
}
