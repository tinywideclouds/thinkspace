import * as ts from 'typescript';

export const MAX_CONTRACT_MEMBERS_SHOWN = 8;

export interface TsSymbolSummary {
  kind: 'interface' | 'type' | 'enum' | 'class' | 'function' | 'const' | 'var';
  name: string;
  exported: boolean;
  signature: string;
}

export function scriptKindForPath(filePath: string): ts.ScriptKind {
  const lower = filePath.toLowerCase();
  if (lower.endsWith('.tsx')) return ts.ScriptKind.TSX;
  if (lower.endsWith('.jsx')) return ts.ScriptKind.JSX;
  if (lower.endsWith('.js') || lower.endsWith('.mjs') || lower.endsWith('.cjs')) {
    return ts.ScriptKind.JS;
  }
  return ts.ScriptKind.TS;
}

export function parseTsSourceFile(filePath: string, content: string): ts.SourceFile {
  return ts.createSourceFile(
    filePath,
    content,
    ts.ScriptTarget.Latest,
    true,
    scriptKindForPath(filePath),
  );
}

const TS_SOURCE_RE = /\.(ts|tsx|mts|cts)$/i;
const TS_DTS_RE = /\.d\.(ts|mts|cts)$/i;
const TS_TEST_RE = /\.(spec|test)\.(ts|tsx|mts|cts|js|jsx|mjs|cjs)$/i;

export function isTypeScriptSourcePath(relPath: string): boolean {
  if (TS_DTS_RE.test(relPath)) {
    return false;
  }
  return TS_SOURCE_RE.test(relPath);
}

export function isTestFilePath(relPath: string): boolean {
  return TS_TEST_RE.test(relPath);
}

export function hasModifier(node: ts.Node, kind: ts.SyntaxKind): boolean {
  if (!ts.canHaveModifiers(node)) {
    return false;
  }
  const mods = ts.getModifiers(node);
  return Boolean(mods?.some((m) => m.kind === kind));
}

export function isNodeExported(node: ts.Node): boolean {
  return (
    hasModifier(node, ts.SyntaxKind.ExportKeyword) ||
    hasModifier(node, ts.SyntaxKind.DefaultKeyword)
  );
}

function collapseWhitespace(text: string): string {
  return text.replace(/\s+/g, ' ').trim();
}

function sliceHeaderBeforeBrace(sf: ts.SourceFile, start: number, bodyStart?: number): string {
  const raw =
    bodyStart !== undefined
      ? sf.text.slice(start, bodyStart)
      : sf.text.slice(start);
  return collapseWhitespace(raw).replace(/\{$/, '').trim();
}

function formatBoundedMemberBlock(prefix: string, members: readonly string[]): string {
  if (members.length === 0) {
    return prefix;
  }
  const visible = members.slice(0, MAX_CONTRACT_MEMBERS_SHOWN);
  if (members.length > MAX_CONTRACT_MEMBERS_SHOWN) {
    visible.push('...');
  }
  return `${prefix} { ${visible.join('; ')} }`;
}

function summarizeInterfaceMembers(sf: ts.SourceFile, iface: ts.InterfaceDeclaration): string[] {
  const summaries: string[] = [];

  for (const member of iface.members) {
    if (ts.isPropertySignature(member) && member.name) {
      const name = member.name.getText(sf);
      const q = member.questionToken ? '?' : '';
      const typePart = member.type ? `: ${collapseWhitespace(member.type.getText(sf))}` : '';
      summaries.push(`${name}${q}${typePart}`);
      continue;
    }

    if (ts.isMethodSignature(member) && member.name) {
      const raw = collapseWhitespace(member.getText(sf)).replace(/;$/, '').trim();
      summaries.push(raw);
      continue;
    }

    if (ts.isCallSignatureDeclaration(member) || ts.isIndexSignatureDeclaration(member)) {
      const raw = collapseWhitespace(member.getText(sf)).replace(/;$/, '').trim();
      summaries.push(raw);
    }
  }

  return summaries;
}

export function inspectTypeScriptSymbols(filePath: string, content: string): TsSymbolSummary[] {
  const sf = parseTsSourceFile(filePath, content);
  const exportedLocalNames = new Set<string>();

  for (const stmt of sf.statements) {
    if (
      ts.isExportDeclaration(stmt) &&
      stmt.exportClause &&
      ts.isNamedExports(stmt.exportClause)
    ) {
      for (const el of stmt.exportClause.elements) {
        exportedLocalNames.add((el.propertyName ?? el.name).text);
      }
    }
  }

  const symbols: TsSymbolSummary[] = [];

  for (const stmt of sf.statements) {
    if (ts.isFunctionDeclaration(stmt) && stmt.name) {
      const name = stmt.name.text;
      const exported = isNodeExported(stmt) || exportedLocalNames.has(name);
      const start = stmt.getStart(sf);
      const end = stmt.body ? stmt.body.getStart(sf) : stmt.getEnd();
      const sig = sliceHeaderBeforeBrace(sf, start, end);
      symbols.push({ kind: 'function', name, exported, signature: sig });
      continue;
    }

    if (ts.isClassDeclaration(stmt) && stmt.name) {
      const name = stmt.name.text;
      const exported = isNodeExported(stmt) || exportedLocalNames.has(name);
      const publicMembers: string[] = [];

      for (const member of stmt.members) {
        if (
          hasModifier(member, ts.SyntaxKind.PrivateKeyword) ||
          hasModifier(member, ts.SyntaxKind.ProtectedKeyword)
        ) {
          continue;
        }
        if (member.name && ts.isPrivateIdentifier(member.name)) {
          continue;
        }

        if (ts.isPropertyDeclaration(member) && member.name && member.type) {
          const propName = member.name.getText(sf);
          const q = member.questionToken ? '?' : '';
          const typePart = collapseWhitespace(member.type.getText(sf));
          publicMembers.push(`${propName}${q}: ${typePart}`);
          continue;
        }

        if (ts.isMethodDeclaration(member) && member.name) {
          const mStart = member.name.getStart(sf);
          const mEnd = member.body ? member.body.getStart(sf) : member.getEnd();
          publicMembers.push(sliceHeaderBeforeBrace(sf, mStart, mEnd));
        }
      }

      const sig = formatBoundedMemberBlock(`class ${name}`, publicMembers);
      symbols.push({ kind: 'class', name, exported, signature: sig });
      continue;
    }

    if (ts.isInterfaceDeclaration(stmt)) {
      const name = stmt.name.text;
      const exported = isNodeExported(stmt) || exportedLocalNames.has(name);
      const members = summarizeInterfaceMembers(sf, stmt);
      const sig = formatBoundedMemberBlock(`interface ${name}`, members);
      symbols.push({ kind: 'interface', name, exported, signature: sig });
      continue;
    }

    if (ts.isTypeAliasDeclaration(stmt)) {
      const name = stmt.name.text;
      const exported = isNodeExported(stmt) || exportedLocalNames.has(name);
      symbols.push({ kind: 'type', name, exported, signature: `type ${name}` });
      continue;
    }

    if (ts.isEnumDeclaration(stmt)) {
      const name = stmt.name.text;
      const exported = isNodeExported(stmt) || exportedLocalNames.has(name);
      symbols.push({ kind: 'enum', name, exported, signature: `enum ${name}` });
      continue;
    }

    if (ts.isVariableStatement(stmt)) {
      const isConst = (stmt.declarationList.flags & ts.NodeFlags.Const) !== 0;
      const stmtExported = isNodeExported(stmt);
      for (const decl of stmt.declarationList.declarations) {
        if (!ts.isIdentifier(decl.name)) continue;
        const name = decl.name.text;
        const exported = stmtExported || exportedLocalNames.has(name);
        const typePart = decl.type ? `: ${collapseWhitespace(decl.type.getText(sf))}` : '';
        const kw = isConst ? 'const' : 'let';
        symbols.push({
          kind: isConst ? 'const' : 'var',
          name,
          exported,
          signature: `${kw} ${name}${typePart}`,
        });
      }
    }
  }

  return symbols;
}

function normalizeAliasPrefix(aliasPattern: string): string {
  const trimmed = aliasPattern.trim();
  const starIdx = trimmed.indexOf('*');
  return starIdx === -1 ? trimmed : trimmed.slice(0, starIdx);
}

/**
 * Extracts internal workspace dependency edges (relative `./` or `../` imports/re-exports
 * plus configured tsconfig path aliases such as `@org/*`) while omitting Node built-ins
 * and third-party npm packages so the Architect sees a clean internal module DAG.
 */
export function extractInternalModuleImports(
  filePath: string,
  content: string,
  aliasPatterns: readonly string[] = [],
): string[] {
  const sf = parseTsSourceFile(filePath, content);
  const exactAliases = new Set<string>();
  const prefixAliases: string[] = [];

  for (const raw of aliasPatterns) {
    const trimmed = raw.trim();
    if (!trimmed) continue;
    if (trimmed.includes('*')) {
      const prefix = normalizeAliasPrefix(trimmed);
      if (prefix) prefixAliases.push(prefix);
    } else {
      exactAliases.add(trimmed);
    }
  }

  const matchesInternal = (specifier: string): boolean => {
    if (specifier.startsWith('./') || specifier.startsWith('../')) {
      return true;
    }
    if (exactAliases.has(specifier)) {
      return true;
    }
    return prefixAliases.some((prefix) => specifier.startsWith(prefix));
  };

  const seen = new Set<string>();
  for (const stmt of sf.statements) {
    if (
      (ts.isImportDeclaration(stmt) || ts.isExportDeclaration(stmt)) &&
      stmt.moduleSpecifier &&
      ts.isStringLiteral(stmt.moduleSpecifier)
    ) {
      const spec = stmt.moduleSpecifier.text.trim();
      if (spec && matchesInternal(spec)) {
        seen.add(spec);
      }
    }
  }

  return [...seen].sort((a, b) => a.localeCompare(b));
}