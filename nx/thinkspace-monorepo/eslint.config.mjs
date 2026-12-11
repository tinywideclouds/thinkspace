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
              sourceTag: 'scope:llm',
              onlyDependOnLibsWithTags: ['scope:llm', 'scope:core', 'scope:shared'],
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

            // --- Architectural Layer Hierarchy ---
            {
              sourceTag: 'type:protos',
              onlyDependOnLibsWithTags: ['type:protos'],
            },
            {
              sourceTag: 'type:util',
              onlyDependOnLibsWithTags: ['type:util'],
            },
            {
              sourceTag: 'type:data-access',
              onlyDependOnLibsWithTags: ['type:data-access', 'type:util'],
            },
            {
              sourceTag: 'type:transport',
              onlyDependOnLibsWithTags: ['type:protos', 'type:util'],
            },
            {
              sourceTag: 'type:facade',
              onlyDependOnLibsWithTags: ['type:protos', 'type:facade', 'type:util', 'scope:shared'],
            },
            {
              sourceTag: 'type:state',
              onlyDependOnLibsWithTags: [
                'type:state',
                'type:facade',
                'type:transport',
                'type:util',
                'type:data-access',
              ],
              notDependOnLibsWithTags: ['type:protos', 'type:ui', 'type:smart-ui', 'type:feature'],
            },
            {
              sourceTag: 'type:ui',
              onlyDependOnLibsWithTags: [
                'type:ui',
                'type:facade',
                'type:state',
                'type:util',
                'type:data-access',
              ],
              notDependOnLibsWithTags: [
                'type:protos',
                'type:transport',
                'type:smart-ui',
                'type:feature',
                'type:app',
              ],
            },
            {
              sourceTag: 'type:smart-ui',
              onlyDependOnLibsWithTags: [
                'type:smart-ui',
                'type:ui',
                'type:state',
                'type:facade',
                'type:util',
                'type:data-access',
              ],
              notDependOnLibsWithTags: ['type:protos', 'type:transport', 'type:feature', 'type:app'],
            },
            {
              sourceTag: 'type:feature',
              onlyDependOnLibsWithTags: [
                'type:feature',
                'type:smart-ui',
                'type:ui',
                'type:state',
                'type:facade',
                'type:util',
                'type:data-access',
              ],
              notDependOnLibsWithTags: ['type:protos', 'type:transport', 'type:app'],
            },
            {
              sourceTag: 'type:app',
              onlyDependOnLibsWithTags: [
                'type:feature',
                'type:smart-ui',
                'type:ui',
                'type:state',
                'type:facade',
                'type:transport',
                'type:protos',
                'type:util',
                'type:data-access',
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