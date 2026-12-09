import type { DemoMemoryEntry, DemoMemorySnapshot, DemoReviewedMemoryDeletion } from '@/services/admin';

export type ReviewedMemoryDeletion = DemoReviewedMemoryDeletion;
export const maxReviewedCoreRunes = 600;

export function buildReviewedDeletion(
  entry: DemoMemoryEntry, snapshot: DemoMemorySnapshot,
  stable: string, dynamic: string, reviewed: boolean, discardPending: boolean,
): ReviewedMemoryDeletion | undefined {
  const positiveDecimal = /^[1-9][0-9]*$/;
  if (!snapshot.core_version || !positiveDecimal.test(snapshot.core_version) ||
      !positiveDecimal.test(entry.id) || !positiveDecimal.test(entry.revision) ||
      snapshot.extracting || !reviewed || !discardPending) return undefined;
  const valid = (value: string) => Array.from(value.trim()).length <= maxReviewedCoreRunes &&
    !/\d{4,}/.test(value) && !/\S+@\S+/.test(value);
  if (!valid(stable) || !valid(dynamic)) return undefined;
  return {
    entry_revision: entry.revision, core_version: snapshot.core_version,
    stable: stable.trim(), dynamic: dynamic.trim(), reviewed: true, discard_pending: true,
  };
}
