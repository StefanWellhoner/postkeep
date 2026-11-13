import { describe, expect, it } from "vitest";
import {
  displayHeaders,
  isSecretHeader,
  redactHeaderValue,
  redactHeaders,
} from "./redactHeaders";

describe("header redaction", () => {
  it("treats Parker’s list and other signature headers as secret", () => {
    expect(isSecretHeader("Authorization")).toBe(true);
    expect(isSecretHeader("COOKIE")).toBe(true);
    expect(isSecretHeader("Proxy-Authorization")).toBe(true);
    expect(isSecretHeader("Postkeep-Signature")).toBe(true);
    expect(isSecretHeader("X-Hub-Signature-256")).toBe(true);
    expect(isSecretHeader("X-Hub-Signature")).toBe(true);
    expect(isSecretHeader("X-Slack-Signature")).toBe(true);
    expect(isSecretHeader("Content-Type")).toBe(false);
    expect(isSecretHeader("X-GitHub-Event")).toBe(false);
  });

  it("keeps a scheme or algorithm prefix and redacts the rest", () => {
    expect(redactHeaderValue("X-Hub-Signature-256", "sha256=abcdef")).toBe(
      "sha256=****",
    );
    expect(redactHeaderValue("Authorization", "Bearer super-secret")).toBe(
      "Bearer ****",
    );
    expect(redactHeaderValue("Authorization", "Basic Zm9v")).toBe("Basic ****");
    expect(redactHeaderValue("Cookie", "session=abc")).toBe("****");
    expect(redactHeaderValue("Postkeep-Signature", "[redacted]")).toBe("****");
    expect(redactHeaderValue("Content-Type", "application/json")).toBe(
      "application/json",
    );
  });

  it("omits request-line headers from the display table", () => {
    const rows = displayHeaders({
      ":method": "POST",
      ":path": "/in/github",
      "Content-Type": "application/json",
      Authorization: "[redacted]",
      "X-Hub-Signature-256": "sha256=deadbeef",
    });
    expect(rows.map((row) => row.name)).toEqual([
      "Content-Type",
      "Authorization",
      "X-Hub-Signature-256",
    ]);
    expect(rows.map((row) => row.value)).toEqual([
      "application/json",
      "****",
      "sha256=****",
    ]);
  });

  it("redacts a whole header map without inventing a verified mark", () => {
    const out = redactHeaders({
      Authorization: "Bearer secret",
      "X-Hub-Signature-256": "sha256=abc",
    });
    expect(out.Authorization).toBe("Bearer ****");
    expect(out["X-Hub-Signature-256"]).toBe("sha256=****");
    expect(JSON.stringify(out)).not.toContain("verified");
    expect(JSON.stringify(out)).not.toContain("secret");
    expect(JSON.stringify(out)).not.toContain("abc");
  });
});
