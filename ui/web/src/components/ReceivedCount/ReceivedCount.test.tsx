import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";
import ReceivedCount from "./ReceivedCount";

describe("ReceivedCount", () => {
  it("shows the delivery count when there were redeliveries", () => {
    render(<ReceivedCount duplicateCount={2} />);
    expect(screen.getByText("Received 3x")).toBeTruthy();
    // Screen readers get words instead of "3x".
    expect(screen.getByText("Received 3 times")).toBeTruthy();
  });

  it("renders nothing for a single delivery or a missing count", () => {
    const { container, rerender } = render(
      <ReceivedCount duplicateCount={0} />,
    );
    expect(container.firstChild).toBeNull();
    rerender(<ReceivedCount />);
    expect(container.firstChild).toBeNull();
  });
});
