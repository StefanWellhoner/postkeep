import { describe, expect, it } from "vitest";
import {
  buildCurlCommand,
  bytesToUtf8,
  decodeBase64Bytes,
  prettyPrintBody,
  shortContentType,
} from "./eventBody";

function b64(text: string): string {
  return btoa(text);
}

describe("event body helpers", () => {
  it("decodes base64 and pretty-prints JSON", () => {
    const bytes = decodeBase64Bytes(b64('{"hello":"world"}'));
    expect(bytesToUtf8(bytes)).toBe('{"hello":"world"}');
    expect(prettyPrintBody('{"hello":"world"}')).toBe(
      '{\n  "hello": "world"\n}',
    );
    expect(prettyPrintBody("not json")).toBeUndefined();
    expect(prettyPrintBody("42")).toBeUndefined();
  });

  it("shortens content types", () => {
    expect(shortContentType("application/json; charset=utf-8")).toBe("JSON");
    expect(shortContentType("text/plain")).toBe("PLAIN");
    expect(shortContentType(undefined)).toBe("—");
  });

  it("builds a curl command with redacted secrets", () => {
    const command = buildCurlCommand("http://localhost:8080", {
      endpoint: "github",
      content_type: "application/json",
      body: b64('{"ok":true}'),
      headers: {
        ":method": "POST",
        ":path": "/in/github",
        "Content-Type": "application/json",
        Authorization: "Bearer super-secret",
        "X-Hub-Signature-256": "sha256=deadbeefcafebabe",
      },
    });
    expect(command).toContain("curl -X POST 'http://localhost:8080/in/github'");
    expect(command).toContain("-H 'Content-Type: application/json'");
    expect(command).toContain("-H 'Authorization: Bearer ****'");
    expect(command).toContain("-H 'X-Hub-Signature-256: sha256=****'");
    expect(command).toContain("-d '{\"ok\":true}'");
    expect(command).not.toContain("super-secret");
    expect(command).not.toContain("deadbeef");
    expect(command).not.toContain("[redacted]");
  });
});
