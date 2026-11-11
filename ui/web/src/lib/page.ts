export const PAGE_SIZE = 20;
export const PAGE_FETCH_LIMIT = PAGE_SIZE + 1;

export function paginate<T>(
  items: readonly T[],
  pageSize = PAGE_SIZE,
): { items: T[]; hasNext: boolean } {
  return {
    items: items.slice(0, pageSize),
    hasNext: items.length > pageSize,
  };
}
