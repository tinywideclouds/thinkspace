import * as ts from 'typescript';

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

export function isTypeScriptSourcePath(relPath: string): boolean {
  return /\.(ts|tsx|mts|cts)$/i.test(relPath) && !/\.d\.(ts|mts|cts)$/i.test(relPath);
}

export function isTestFilePath(relPath: string): boolean {
  return /\.(spec|test)\.(ts|tsx|mts|cts|js|jsx|mjs|cjs)$/i.test(relPath);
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
      const publicMethods: string[] = [];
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
        if (ts.isMethodDeclaration(member) && member.name) {
          const mName = member.name.getText(sf);
          const mStart = member.name.getStart(sf);
          const mEnd = member.body ? member.body.getStart(sf) : member.getEnd();
          publicMethods.push(sliceHeaderBeforeBrace(sf, mStart, mEnd));
        }
      }
      const sig =
        publicMethods.length > 0
          ? `class ${name} { ${publicMethods.join('; ')} }`
          : `class ${name}`;
      symbols.push({ kind: 'class', name, exported, signature: sig });
      continue;
    }

    if (ts.isInterfaceDeclaration(stmt)) {
      const name = stmt.name.text;
      const exported = isNodeExported(stmt) || exportedLocalNames.has(name);
      symbols.push({ kind: 'interface', name, exported, signature: `interface ${name}` });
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