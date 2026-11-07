import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import Button from "./Button";
describe("Button", () => {
  it("supports native accessible click and disabled behavior", () => {
    const click = vi.fn();
    const { rerender } = render(<Button onClick={click}>Replay</Button>);
    fireEvent.click(screen.getByRole("button", { name: "Replay" }));
    expect(click).toHaveBeenCalledTimes(1);
    rerender(
      <Button disabled onClick={click}>
        Replay
      </Button>,
    );
    fireEvent.click(screen.getByRole("button", { name: "Replay" }));
    expect(click).toHaveBeenCalledTimes(1);
  });
});
