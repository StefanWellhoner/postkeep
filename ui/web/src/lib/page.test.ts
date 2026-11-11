import { describe, expect, it } from "vitest";
import { PAGE_SIZE, paginate } from "./page";

describe("paginate", () => {
  it("disables Next when the page is full but there is no extra row", () => {
    const items = Array.from({ length: PAGE_SIZE }, (_, index) => index + 1);
    const page = paginate(items);
    expect(page.items).toEqual(items);
    expect(page.hasNext).toBe(false);
  });

  it("enables Next only when the API returned more than one page", () => {
    const items = Array.from(
      { length: PAGE_SIZE + 1 },
      (_, index) => index + 1,
    );
    const page = paginate(items);
    expect(page.items).toHaveLength(PAGE_SIZE);
    expect(page.items.at(-1)).toBe(PAGE_SIZE);
    expect(page.hasNext).toBe(true);
  });

  it("treats a short or empty list as the last page", () => {
    expect(paginate([]).hasNext).toBe(false);
    expect(paginate([1, 2, 3]).items).toEqual([1, 2, 3]);
    expect(paginate([1, 2, 3]).hasNext).toBe(false);
  });
});
