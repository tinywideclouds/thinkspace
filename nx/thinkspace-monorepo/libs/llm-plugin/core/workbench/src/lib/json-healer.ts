const ANCHORED_KEY_RE = /\{\s*"(thought|patches|adopt_files)"\s*:/;

function extractBalancedJsonObject(input: string, startIdx: number): string | null {
  if (startIdx < 0 || startIdx >= input.length || input[startIdx] !== '{') {
    return null;
  }
  let depth = 0;
  let inString = false;
  let escaped = false;

  for (let i = startIdx; i < input.length; i++) {
    const ch = input[i];
    if (inString) {
      if (escaped) {
        escaped = false;
      } else if (ch === '\\') {
        escaped = true;
      } else if (ch === '"') {
        inString = false;
      }
      continue;
    }
    if (ch === '"') {
      inString = true;
    } else if (ch === '{') {
      depth++;
    } else if (ch === '}') {
      depth--;
      if (depth === 0) {
        return input.slice(startIdx, i + 1).trim();
      }
    }
  }
  return null;
}

function sanitizeJsonStringEscapes(raw: string): string {
  let out = '';
  let inString = false;

  for (let i = 0; i < raw.length; i++) {
    const ch = raw[i];
    if (!inString) {
      if (ch === '"') {
        inString = true;
      }
      out += ch;
      continue;
    }

    if (ch === '"') {
      inString = false;
      out += ch;
      continue;
    }

    if (ch !== '\\') {
      const code = ch.charCodeAt(0);
      if (code < 0x20) {
        if (ch === '\n') out += '\\n';
        else if (ch === '\r') out += '\\r';
        else if (ch === '\t') out += '\\t';
        else out += `\\u${code.toString(16).padStart(4, '0')}`;
        continue;
      }
      out += ch;
      continue;
    }

    if (i + 1 >= raw.length) {
      out += ch;
      continue;
    }

    const next = raw[i + 1];
    if ('"\\/bfnrt'.includes(next)) {
      out += '\\' + next;
      i++;
      continue;
    }
    if (next === 'u') {
      const hex = raw.slice(i + 2, i + 6);
      if (/^[0-9a-fA-F]{4}$/.test(hex)) {
        out += raw.slice(i, i + 6);
        i += 5;
        continue;
      }
      out += 'u';
      i++;
      continue;
    }

    out += next;
    i++;
  }
  return out;
}

export function healLlmJsonPayload(raw: string): string {
  let current = (raw || '').trim();
  if (!current) {
    return current;
  }

  if (current.startsWith('{')) {
    const direct = extractBalancedJsonObject(current, 0);
    if (direct && direct.length === current.length) {
      return sanitizeJsonStringEscapes(direct);
    }
  }

  const fenceOpen = current.indexOf('```');
  const anchoredBeforeFence = ANCHORED_KEY_RE.exec(current);
  if (
    fenceOpen !== -1 &&
    (!anchoredBeforeFence || anchoredBeforeFence.index > fenceOpen)
  ) {
    const afterOpen = current.slice(fenceOpen + 3);
    const nl = afterOpen.indexOf('\n');
    const body =
      nl !== -1 && !/[{}":]/.test(afterOpen.slice(0, nl).trim())
        ? afterOpen.slice(nl + 1)
        : afterOpen;
    const trimmedBody = body.trimStart();
    if (trimmedBody.startsWith('{')) {
      const balanced = extractBalancedJsonObject(trimmedBody, 0);
      if (balanced) {
        return sanitizeJsonStringEscapes(balanced);
      }
    }
    const lastFence = body.lastIndexOf('```');
    if (lastFence !== -1) {
      current = body.slice(0, lastFence).trim();
    }
  }

  const anchored = ANCHORED_KEY_RE.exec(current);
  if (anchored) {
    const balanced = extractBalancedJsonObject(current, anchored.index);
    if (balanced) {
      return sanitizeJsonStringEscapes(balanced);
    }
  }

  const firstBrace = current.indexOf('{');
  if (firstBrace !== -1) {
    const balanced = extractBalancedJsonObject(current, firstBrace);
    if (balanced) {
      return sanitizeJsonStringEscapes(balanced);
    }
  }

  return sanitizeJsonStringEscapes(current);
}