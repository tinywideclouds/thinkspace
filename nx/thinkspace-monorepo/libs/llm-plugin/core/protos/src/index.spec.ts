import { create } from '@bufbuild/protobuf';
import { describe, it, expect } from 'vitest';
import {
  PluginCapabilitiesSchema,
  ThinkStatePluginService,
  TreeEntrySchema,
} from './index';

describe('llm-plugin-core-protos', () => {
  it('exports generated ThinkStatePluginService and message schemas from go/proto', () => {
    expect(ThinkStatePluginService.typeName).toBe('thinkspace.plugin.v1.ThinkStatePluginService');

    const caps = create(PluginCapabilitiesSchema, {
      name: 'typescript',
      defaultPatchFormat: 'ts_ast_json',
    });
    expect(caps.name).toBe('typescript');

    const entry = create(TreeEntrySchema, {
      path: 'src/index.ts',
      name: 'index.ts',
      isDir: false,
      sizeBytes: 128n,
    });
    expect(entry.path).toBe('src/index.ts');
    expect(entry.sizeBytes).toBe(128n);
  });
});