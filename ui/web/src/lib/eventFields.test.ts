import { describe, expect, it } from "vitest";

import { eventMethod, eventPath } from "./eventFields";

describe("eventMethod", () => {
  it("prefers the first-class method field", () => {
    expect(
      eventMethod({
        method: "PUT",
        endpoint: "github",
        headers: { ":method": "POST" },
      }),
    ).toBe("PUT");
  });

  it("falls back to the :method header used on event detail", () => {
    expect(
      eventMethod({ endpoint: "github", headers: { ":method": "PATCH" } }),
    ).toBe("PATCH");
  });

  it("shows an em dash when neither field nor header is set", () => {
    expect(eventMethod({ endpoint: "github" })).toBe("—");
    expect(eventMethod({ method: "", endpoint: "github", headers: {} })).toBe(
      "—",
    );
  });
});

describe("eventPath", () => {
  it("prefers the first-class path field", () => {
    expect(
      eventPath({
        path: "/in/stripe",
        endpoint: "github",
        headers: { ":path": "/in/github" },
      }),
    ).toBe("/in/stripe");
  });

  it("falls back to the :path header used on event detail", () => {
    expect(
      eventPath({ endpoint: "github", headers: { ":path": "/in/github" } }),
    ).toBe("/in/github");
  });

  it("falls back to /in/{endpoint} when path is missing", () => {
    expect(eventPath({ endpoint: "github" })).toBe("/in/github");
  });

  it("shows an em dash when path and endpoint are both missing", () => {
    expect(eventPath({ endpoint: "" })).toBe("—");
  });
});
