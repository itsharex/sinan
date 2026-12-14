export type SearchItemLike = { key: string };

export type SearchSelection = { key: string; manual: boolean };

export type SearchUpdateLike<T extends SearchItemLike = SearchItemLike> = {
  queryId: string;
  items?: T[] | null;
  failures?: string[] | null;
  done: boolean;
};

export type AppliedSearchUpdate<T extends SearchItemLike> = {
  applied: boolean;
  items: T[];
  selection: SearchSelection;
  settled: boolean;
  failures: number;
  lastAppliedQueryId: string;
};

/**
 * Merges an incoming search:update event while preserving previous results
 * until the new query produces items or settles as empty.
 */
export function applySearchUpdate<T extends SearchItemLike>(
  current: { items: T[]; selection: SearchSelection; settled: boolean; failures: number; lastAppliedQueryId: string },
  update: SearchUpdateLike<T>,
  activeQueryId: string,
  filterItems?: (items: T[]) => T[],
): AppliedSearchUpdate<T> {
  if (!activeQueryId || update.queryId !== activeQueryId) {
    return { applied: false, ...current };
  }
  const raw = update.items ?? [];
  const next = filterItems ? filterItems(raw) : raw;
  // Avoid flashing an empty list from an incomplete intermediate update while
  // previous results are still shown.
  if (!update.done && next.length === 0 && current.items.length > 0 && current.lastAppliedQueryId !== update.queryId) {
    return { applied: false, ...current };
  }
  const sameQuery = current.lastAppliedQueryId === update.queryId;
  const selection: SearchSelection = sameQuery && current.selection.manual && next.some(item => item.key === current.selection.key)
    ? current.selection
    : { key: next[0]?.key ?? '', manual: false };
  return {
    applied: true,
    items: next,
    selection,
    settled: update.done || next.length > 0 || current.settled,
    failures: update.failures?.length ?? 0,
    lastAppliedQueryId: update.queryId,
  };
}

export function shouldShowResultsPanel(hasQuery: boolean, itemCount: number, settled: boolean): boolean {
  return hasQuery && (itemCount > 0 || settled);
}
