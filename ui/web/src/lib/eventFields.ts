import type { EventItem } from "../api/schemas";

const METHOD_KEY = ":method";
const PATH_KEY = ":path";

export function eventMethod(event: EventItem): string {
  return event.headers[METHOD_KEY] || "—";
}

export function eventPath(event: EventItem): string {
  return (
    event.headers[PATH_KEY] || (event.endpoint ? `/in/${event.endpoint}` : "—")
  );
}
