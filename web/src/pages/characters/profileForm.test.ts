import { describe, expect, it } from 'vitest';
import type { Character, CharacterInput } from '@/services/admin';
import { characterSaveInput } from './profileForm';

const legacy: Character = {
  id: 1, code: 'keeper', name: 'Keeper', persona: 'legacy', description: '',
  revision: 3, created_at: '', updated_at: '',
};
const values: CharacterInput = { name: 'Keeper', persona: 'legacy', profile: { schema_version: 1, identity: 'Lighthouse keeper' } };

describe('characterSaveInput', () => {
  it('preserves legacy requests and pins edit revision', () => {
    expect(characterSaveInput(values, false, legacy)).toEqual({
      name: 'Keeper', persona: 'legacy', expected_revision: 3,
    });
  });
  it('sends only the structured runtime definition when migrating', () => {
    const payload = characterSaveInput(values, true, legacy);
    expect(payload.profile?.identity).toBe('Lighthouse keeper');
    expect(payload.persona).toBe('');
    expect(payload.expected_revision).toBe(3);
  });
  it('rejects missing revision, downgrade and incomplete examples', () => {
    expect(() => characterSaveInput(values, true, { ...legacy, revision: undefined })).toThrow();
    expect(() => characterSaveInput(values, false, { ...legacy, profile: values.profile })).toThrow();
    expect(() => characterSaveInput({
      ...values, profile: {
        schema_version: 1, identity: 'Keeper',
        examples: [{ id: 'example_1', priority: 50, enabled: true, messages: [{ role: 'user', content: 'hello' }] }],
      },
    }, true)).toThrow();
  });
});
