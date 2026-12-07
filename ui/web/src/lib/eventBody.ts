import { eventMethod, eventPath, type EventRequestLike } from "./eventFields";
import { redactHeaders } from "./redactHeaders";

export function decodeBase64Bytes(value: string): Uint8Array {
  if (value === "") {
    return new Uint8Array();
  }
  const binary = atob(value);
  const bytes = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i += 1) {
    bytes[i] = binary.charCodeAt(i);
  }
  return bytes;
}

export function bytesToUtf8(bytes: Uint8Array): string | undefined {
  try {
    return new TextDecoder("utf-8", { fatal: true }).decode(bytes);
  } catch {
    return undefined;
  }
}

export function prettyPrintBody(text: string): string | undefined {
  try {
    const value: unknown = JSON.parse(text);
    if (value !== null && typeof value === "object") {
      return JSON.stringify(value, null, 2);
    }
  } catch {
    return undefined;
  }
  return undefined;
}

export function shortContentType(contentType: string | undefined): string {
  if (!contentType) {
    return "—";
  }
  const mime = contentType.split(";", 1)[0]?.trim().toLowerCase() ?? "";
  if (mime === "application/json" || mime.endsWith("+json")) {
    return "JSON";
  }
  if (
    mime === "application/xml" ||
    mime.endsWith("+xml") ||
    mime === "text/xml"
  ) {
    return "XML";
  }
  if (mime.startsWith("text/")) {
    return mime.slice("text/".length).toUpperCase() || mime;
  }
  return mime || contentType;
}

export type CurlEvent = EventRequestLike & {
  body: string;
  content_type?: string;
};

export function buildCurlCommand(origin: string, event: CurlEvent): string {
  const method = eventMethod(event);
  const path = eventPath(event);
  const url = `${origin}${path === "—" ? `/in/${event.endpoint}` : path}`;
  const parts = [
    `curl -X ${method === "—" ? "POST" : method} ${shellSingleQuote(url)}`,
  ];
  const headers = redactHeaders(event.headers ?? {});
  for (const [name, value] of Object.entries(headers)) {
    if (name.startsWith(":")) {
      continue;
    }
    parts.push(`-H ${shellSingleQuote(`${name}: ${value}`)}`);
  }
  const bytes = decodeBase64Bytes(event.body);
  const text = bytesToUtf8(bytes);
  if (text !== undefined && text.length > 0) {
    parts.push(`-d ${shellSingleQuote(text)}`);
  } else if (bytes.length > 0) {
    parts.push("# body omitted: not valid UTF-8");
  }
  return parts.join(" ");
}

function shellSingleQuote(value: string): string {
  return "'" + value.replaceAll("'", "'\\''") + "'";
}
