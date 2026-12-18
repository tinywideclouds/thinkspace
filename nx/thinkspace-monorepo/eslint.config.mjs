import nx from '@nx/eslint-plugin';

export default [
  ...nx.configs['flat/base'],
  ...nx.configs['flat/typescript'],
  ...nx.configs['flat/javascript'],
  {
    ignores: [
      '**/dist',
      '**/vite.config.*.timestamp*',
      '**/vitest.config.*.timestamp*',
    ],
  },
  {
    files: ['**/*.ts', '**/*.tsx', '**/*.js', '**/*.jsx'],
    rules: {
      '@nx/enforce-module-boundaries': [
        'error',
        {
          enforceBuildableLibDependency: true,
          allow: ['^.*/eslint(\\.base)?\\.config\\.[cm]?[jt]s$'],
          depConstraints: [
            // --- Scope Isolation ---
            {
              sourceTag: 'scope:core',
              onlyDependOnLibsWithTags: ['scope:core', 'scope:shared'],
            },
            {
              sourceTag: 'scope:badger',
              onlyDependOnLibsWithTags: [
                'scope:badger',
                'scope:core',
                'scope:shared',
              ],
            },
            {
              sourceTag: 'scope:llm',
              onlyDependOnLibsWithTags: [
                'scope:llm',
                'scope:badger',
                'scope:core',
                'scope:shared',
              ],
            },
            {
              sourceTag: 'scope:llm-plugin',
              onlyDependOnLibsWithTags: [
                'scope:llm-plugin',
                'scope:core',
                'scope:shared',
              ],
            },
            {
              sourceTag: 'scope:contexter',
              onlyDependOnLibsWithTags: ['scope:contexter'],
            },
            {
              sourceTag: 'scope:shared',
              onlyDependOnLibsWithTags: ['scope:shared'],
            },
            {
              sourceTag: 'scope:api',
              onlyDependOnLibsWithTags: ['scope:api', 'scope:shared'],
            },

            // --- Strict Hexagonal Layer Hierarchy ---
            {
              sourceTag: 'type:protos',
              onlyDependOnLibsWithTags: ['type:protos'],
            },
            {
              sourceTag: 'type:util',
              onlyDependOnLibsWithTags: ['type:util'],
            },
            {
              sourceTag: 'type:domain',
              onlyDependOnLibsWithTags: [
                'type:domain',
                'type:util',
                'scope:shared',
              ],
              notDependOnLibsWithTags: [
                'type:protos',
                'type:facade',
                'type:transport',
                'type:data-access',
                'type:state',
                'type:ui',
                'type:feature',
                'type:app',
              ],
            },
            {
              sourceTag: 'type:transport',
              onlyDependOnLibsWithTags: ['type:protos', 'type:util'],
            },
            {
              sourceTag: 'type:facade',
              onlyDependOnLibsWithTags: [
                'type:protos',
                'type:domain',
                'type:facade',
                'type:util',
                'scope:shared',
              ],
              notDependOnLibsWithTags: [
                'type:data-access',
                'type:state',
                'type:ui',
                'type:feature',
                'type:transport',
                'type:app',
              ],
            },
            {
              sourceTag: 'type:data-access',
              onlyDependOnLibsWithTags: [
                'type:data-access',
                'type:domain',
                'type:facade',
                'type:transport',
                'type:util',
              ],
              notDependOnLibsWithTags: [
                'type:protos',
                'type:state',
                'type:ui',
                'type:feature',
                'type:app',
              ],
            },
            {
              sourceTag: 'type:state',
              onlyDependOnLibsWithTags: [
                'type:state',
                'type:domain',
                'type:data-access',
                'type:util',
              ],
              notDependOnLibsWithTags: [
                'type:protos',
                'type:facade',
                'type:transport',
                'type:ui',
                'type:feature',
                'type:app',
              ],
            },
            {
              sourceTag: 'type:ui',
              onlyDependOnLibsWithTags: ['type:ui', 'type:domain', 'type:util'],
              notDependOnLibsWithTags: [
                'type:protos',
                'type:facade',
                'type:transport',
                'type:data-access',
                'type:state',
                'type:feature',
                'type:app',
              ],
            },
            {
              sourceTag: 'type:feature',
              onlyDependOnLibsWithTags: [
                'type:feature',
                'type:ui',
                'type:domain',
                'type:state',
                'type:util',
                'type:data-access',
              ],
              notDependOnLibsWithTags: [
                'type:protos',
                'type:facade',
                'type:transport',
                'type:app',
              ],
            },
            {
              sourceTag: 'type:app',
              onlyDependOnLibsWithTags: [
                'type:feature',
                'type:ui',
                'type:domain',
                'type:data-access',
                'type:state',
                'type:transport',
                'type:protos',
                'type:util',
              ],
            },
            {
              sourceTag: 'type:data',
              onlyDependOnLibsWithTags: ['type:data'],
            },
          ],
        },
      ],
    },
  },
  {
    files: [
      '**/*.ts',
      '**/*.tsx',
      '**/*.cts',
      '**/*.mts',
      '**/*.js',
      '**/*.jsx',
      '**/*.cjs',
      '**/*.mjs',
    ],
    rules: {},
  },
];
