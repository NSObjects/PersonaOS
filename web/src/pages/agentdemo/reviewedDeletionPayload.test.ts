import type { DemoMemoryEntry, DemoMemorySnapshot } from '@/services/admin';
import { buildReviewedDeletion } from './reviewedDeletionPayload';

const entry: DemoMemoryEntry = {
  id: '9007199254740993', revision: '9007199254740995', kind: 'preference',
  content: '喜欢陶艺', source_quote: '我喜欢陶艺', source_at: '', created_at: '', updated_at: '',
};
const snapshot: DemoMemorySnapshot = {
  character_id: 3, character_name: '角色', extracting: false,
  core_version: '9007199254740997', stable: '喜欢陶艺，喜欢阅读',
};

describe('reviewed memory deletion', () => {
  it('requires both explicit confirmations and retains exact versions', () => {
    expect(buildReviewedDeletion(entry, snapshot, '喜欢阅读', '', false, true)).toBeUndefined();
    expect(buildReviewedDeletion(entry, snapshot, '喜欢阅读', '', true, false)).toBeUndefined();
    expect(buildReviewedDeletion(entry, snapshot, ' 喜欢阅读 ', '', true, true)).toEqual({
      entry_revision: entry.revision, core_version: snapshot.core_version,
      stable: '喜欢阅读', dynamic: '', reviewed: true, discard_pending: true,
    });
  });

  it('rejects stale unavailable or busy review state and invalid summary text', () => {
    expect(buildReviewedDeletion(entry, { ...snapshot, core_version: undefined }, '', '', true, true)).toBeUndefined();
    expect(buildReviewedDeletion(entry, { ...snapshot, extracting: true }, '', '', true, true)).toBeUndefined();
    expect(buildReviewedDeletion(entry, { ...snapshot, core_version: '0' }, '', '', true, true)).toBeUndefined();
    expect(buildReviewedDeletion(entry, snapshot, '字'.repeat(601), '', true, true)).toBeUndefined();
    expect(buildReviewedDeletion(entry, snapshot, '', '1234', true, true)).toBeUndefined();
    expect(buildReviewedDeletion(entry, snapshot, '', 'test@example.com', true, true)).toBeUndefined();
    expect(buildReviewedDeletion(entry, snapshot, '🙂'.repeat(600), '', true, true)?.stable).toBe('🙂'.repeat(600));
  });
});
