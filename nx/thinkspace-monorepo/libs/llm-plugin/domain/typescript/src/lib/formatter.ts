import * as prettier from 'prettier';

const PARSER_BY_EXT: Array<[string, prettier.BuiltInParserName]> = [
  ['.tsx', 'typescript'],
  ['.mts', 'typescript'],
  ['.cts', 'typescript'],
  ['.ts', 'typescript'],
  ['.jsx', 'babel'],
  ['.mjs', 'babel'],
  ['.cjs', 'babel'],
  ['.js', 'babel'],
  ['.json', 'json'],
  ['.html', 'html'],
  ['.scss', 'scss'],
  ['.css', 'css'],
  ['.md', 'markdown'],
];

function resolvePrettierParser(filePath: string): prettier.BuiltInParserName | null {
  const lower = filePath.toLowerCase();
  for (const [ext, parser] of PARSER_BY_EXT) {
    if (lower.endsWith(ext)) {
      return parser;
    }
  }
  return null;
}

/**
 * Formats written source text with Prettier when enabled, degrading gracefully
 * to raw text on syntax errors so `tsc --noEmit` surfaces exact compiler diagnostics.
 */
export async function formatTypeScriptSource(
  cleanPath: string,
  sourceText: string,
  enabled = true,
): Promise<string> {
  if (!enabled) {
    return sourceText;
  }
  const parser = resolvePrettierParser(cleanPath);
  if (!parser) {
    return sourceText;
  }
  try {
    return await prettier.format(sourceText, {
      parser,
      filepath: cleanPath,
      singleQuote: true,
      trailingComma: 'all',
      printWidth: 100,
    });
  } catch {
    return sourceText;
  }
}