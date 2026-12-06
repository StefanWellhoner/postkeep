import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";
import ReceivedCount from "./ReceivedCount";

describe("ReceivedCount", () => {
  it("shows a StatusBadge with a multiplication sign and a title", () => {
    render(<ReceivedCount duplicateCount={2} />);
    const chip = screen.getByText("Received 3×");
    expect(chip).toBeTruthy();
    const badge = chip.closest(".status-badge");
    expect(badge).toBeTruthy();
    expect(badge?.className).toContain("status-badge--color-neutral");
    expect(badge?.querySelector(".status-badge__dot")).toBeNull();
    expect(badge?.getAttribute("title")).toBe("Received 3 times");
    expect(screen.getByText("Received 3 times")).toBeTruthy();
  });

  it("groups large delivery counts", () => {
    render(<ReceivedCount duplicateCount={999} />);
    expect(screen.getByText("Received 1,000×")).toBeTruthy();
    expect(screen.getByTitle("Received 1,000 times")).toBeTruthy();
  });

  it("renders nothing for a single delivery or a missing count", () => {
    const { container, rerender } = render(
      <ReceivedCount duplicateCount={0} />,
    );
    expect(container.firstChild).toBeNull();
    rerender(<ReceivedCount />);
    expect(container.firstChild).toBeNull();
    rerender(<ReceivedCount duplicateCount={1} />);
    expect(screen.getByText("Received 2×")).toBeTruthy();
  });
});
