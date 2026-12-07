export type EventRequestLike = {
  headers?: Record<string, string>;
  method?: string;
  path?: string;
  endpoint: string;
};

const METHOD_KEY = ":method";
const PATH_KEY = ":path";

/** Prefer the first-class list fields; fall back to stored pseudo-headers. */
export function eventMethod(event: EventRequestLike): string {
  return event.method || event.headers?.[METHOD_KEY] || "—";
}

export function eventPath(event: EventRequestLike): string {
  return (
    event.path ||
    event.headers?.[PATH_KEY] ||
    (event.endpoint ? `/in/${event.endpoint}` : "—")
  );
}
