import { useCallback, useState } from "react";

export function useCursorPages() {
  const [cursors, setCursors] = useState<Array<string | undefined>>([
    undefined,
  ]);
  const pageIndex = cursors.length - 1;
  const cursor = cursors[pageIndex];

  const next = useCallback((nextCursor: string) => {
    setCursors((pages) => [...pages, nextCursor]);
  }, []);

  const previous = useCallback(() => {
    setCursors((pages) => (pages.length > 1 ? pages.slice(0, -1) : pages));
  }, []);

  const reset = useCallback(() => {
    setCursors([undefined]);
  }, []);

  return {
    cursor,
    pageIndex,
    isFirst: pageIndex === 0,
    next,
    previous,
    reset,
  };
}
