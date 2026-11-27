import { describe, it, expect } from 'vitest';
import { create } from '@bufbuild/protobuf';
import { AvailableSpacesSchema } from '@org/llm-core-protos';
import { mapAvailableSpaces } from './spaces.mapper';

describe('spaces.mapper', () => {
  it('should map AvailableSpaces proto entries into SpaceInfo domain objects', () => {
    const proto = create(AvailableSpacesSchema, {
      spaces: [
        { id: 'golang', name: 'Golang', isConfigured: true },
        { id: 'draft', name: 'Draft', isConfigured: false },
      ],
    });

    expect(mapAvailableSpaces(proto)).toEqual([
      { id: 'golang', name: 'Golang', isConfigured: true },
      { id: 'draft', name: 'Draft', isConfigured: false },
    ]);
  });

  it('should return an empty array when no spaces are present', () => {
    const proto = create(AvailableSpacesSchema, { spaces: [] });
    expect(mapAvailableSpaces(proto)).toEqual([]);
  });
});