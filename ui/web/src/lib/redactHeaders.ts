const API_REDACTED = "[redacted]";
const REDACTED = "****";

const SECRET_HEADER_NAMES = new Set([
  "authorization",
  "proxy-authorization",
  "cookie",
  "postkeep-signature",
]);

const PREFIX_PATTERN = /^(sha256=|sha1=|sha512=|md5=|bearer |basic |token )/i;

/** Pseudo-headers that describe the request line, shown in the metadata row. */
export const REQUEST_LINE_HEADERS = new Set([":method", ":path"]);

export function isRequestLineHeader(name: string): boolean {
  return REQUEST_LINE_HEADERS.has(name.toLowerCase());
}

export function isSecretHeader(name: string): boolean {
  const lower = name.toLowerCase();
  if (SECRET_HEADER_NAMES.has(lower)) {
    return true;
  }
  return lower.includes("signature");
}

/**
 * Display form of a header value. Secret and signature headers keep a
 * visible scheme or algorithm prefix and replace the rest with ****.
 * Values the API already replaced with [redacted] become ****.
 */
export function redactHeaderValue(name: string, value: string): string {
  if (!isSecretHeader(name)) {
    return value;
  }
  if (value === API_REDACTED || value === REDACTED) {
    return REDACTED;
  }
  const match = PREFIX_PATTERN.exec(value);
  if (match) {
    return `${match[1]}${REDACTED}`;
  }
  return REDACTED;
}

export function redactHeaders(
  headers: Record<string, string>,
): Record<string, string> {
  const out: Record<string, string> = {};
  for (const [name, value] of Object.entries(headers)) {
    out[name] = redactHeaderValue(name, value);
  }
  return out;
}

export function displayHeaders(
  headers: Record<string, string>,
): Array<{ name: string; value: string }> {
  return Object.entries(headers)
    .filter(([name]) => !isRequestLineHeader(name))
    .map(([name, value]) => ({
      name,
      value: redactHeaderValue(name, value),
    }));
}
