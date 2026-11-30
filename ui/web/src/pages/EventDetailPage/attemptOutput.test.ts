import { describe, expect, it } from "vitest";
import { formatAttemptOutput } from "./attemptOutput";

describe("formatAttemptOutput", () => {
  it("quotes short output", () => {
    expect(formatAttemptOutput("<html>502 Bad Gateway</html>", false)).toBe(
      'output: "<html>502 Bad Gateway</html>"',
    );
  });

  it("tight-truncates long output and marks it truncated", () => {
    expect(
      formatAttemptOutput("<html>a long document of failure text</html>", true),
    ).toBe('output: "<html>a long documen… text</html>" (truncated)');
  });

  it("does not split a surrogate pair at the cut", () => {
    const text = `${"x".repeat(19)}👍${"y".repeat(21)}`;
    const formatted = formatAttemptOutput(text, false);
    expect(formatted).toContain("👍");
    expect(formatted).not.toMatch(/\uD83D(?!\uDC4D)/);
    expect(formatted).toBe(
      `output: "${"x".repeat(19)}👍…${"y".repeat(12)}" (truncated)`,
    );
  });
});
