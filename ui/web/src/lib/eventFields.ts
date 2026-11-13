export type EventRequestLike = {
  headers: Record<string, string>;
  endpoint: string;
};

const METHOD_KEY = ":method";
const PATH_KEY = ":path";

export function eventMethod(event: EventRequestLike): string {
  return event.headers[METHOD_KEY] || "—";
}

export function eventPath(event: EventRequestLike): string {
  return (
    event.headers[PATH_KEY] || (event.endpoint ? `/in/${event.endpoint}` : "—")
  );
}
