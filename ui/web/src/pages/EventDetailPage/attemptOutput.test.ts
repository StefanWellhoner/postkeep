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
});
