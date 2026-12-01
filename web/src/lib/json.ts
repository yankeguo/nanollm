export const jsonRowCharacters = 2048;
export const jsonRowHeight = 24;

export type JsonRow = {
  text: string;
  inString: boolean;
  escaped: boolean;
  isKey: boolean;
  afterKey: boolean;
  literal?: "json-number" | "json-boolean" | "json-null";
};

function isJsonWhitespace(char: string): boolean {
  return char === " " || char === "\n" || char === "\r" || char === "\t";
}

function isJsonDelimiter(char: string): boolean {
  return isJsonWhitespace(char) || char === "," || char === "{" || char === "}" || char === "[" || char === "]" || char === ":";
}

/** Format valid JSON without changing numeric lexemes, strings, or duplicate keys. */
export function formatJson(text: string): string {
  let output = "";
  let indent = "";
  let index = 0;
  while (index < text.length) {
    const char = text.charAt(index);
    if (isJsonWhitespace(char)) {
      index++;
      continue;
    }
    if (char === '"') {
      const start = index++;
      let escaped = false;
      while (index < text.length) {
        const current = text.charAt(index++);
        if (escaped) escaped = false;
        else if (current === "\\") escaped = true;
        else if (current === '"') break;
      }
      output += text.slice(start, index);
      continue;
    }
    if (char === "{" || char === "[") {
      let next = index + 1;
      while (next < text.length && isJsonWhitespace(text.charAt(next))) next++;
      const empty = (char === "{" && text.charAt(next) === "}") || (char === "[" && text.charAt(next) === "]");
      output += char;
      if (empty) {
        output += text.charAt(next);
        index = next + 1;
      } else {
        indent += "  ";
        output += "\n" + indent;
        index = next;
      }
      continue;
    }
    if (char === "}" || char === "]") {
      indent = indent.slice(0, -2);
      output += "\n" + indent + char;
      index++;
      continue;
    }
    if (char === ",") {
      output += ",\n" + indent;
      index++;
      continue;
    }
    if (char === ":") {
      output += ": ";
      index++;
      continue;
    }
    const start = index;
    while (index < text.length && !isJsonDelimiter(text.charAt(index))) index++;
    output += text.slice(start, index);
  }
  return output;
}

export class JsonRowSet {
  readonly length: number;

  constructor(
    private readonly source: string,
    private readonly starts: number[],
    private readonly ends: number[],
    private readonly states: number[],
  ) {
    this.length = states.length;
  }

  at(index: number): JsonRow {
    const state = this.states[index];
    return {
      text: this.source.slice(this.starts[index], this.ends[index]),
      inString: (state & 1) !== 0,
      escaped: (state & 2) !== 0,
      isKey: (state & 4) !== 0,
      afterKey: (state & 8) !== 0,
      literal: (state & 16) !== 0 ? "json-number" : (state & 32) !== 0 ? "json-boolean" : (state & 64) !== 0 ? "json-null" : undefined,
    };
  }

  slice(start: number, end: number): JsonRow[] {
    const rows: JsonRow[] = [];
    const last = Math.min(end, this.length);
    for (let index = start; index < last; index++) rows.push(this.at(index));
    return rows;
  }
}

export type JsonToken = {
  text: string;
  className?: "json-key" | "json-string" | "json-number" | "json-boolean" | "json-null";
};

/**
 * Split already-formatted JSON into fixed-height visual rows. A single long
 * JSON string may span rows, so each row remembers whether it starts inside a
 * string; this keeps highlighting correct without tokenizing off-screen rows.
 */
export function jsonRows(text: string): JsonRowSet {
  const starts: number[] = [];
  const ends: number[] = [];
  const states: number[] = [];
  let lineStart = 0;

  while (lineStart <= text.length) {
    const newline = text.indexOf("\n", lineStart);
    const lineEnd = newline < 0 ? text.length : newline;
    let rowStart = lineStart;
    let inString = false;
    let escaped = false;
    let stringKey = false;
    let stringStartRow = -1;
    let afterKey = false;
    let literal = 0;

    while (rowStart <= lineEnd) {
      let rowEnd = Math.min(rowStart + jsonRowCharacters, lineEnd);
      if (rowEnd < lineEnd && rowEnd > rowStart) {
        const previous = text.charCodeAt(rowEnd - 1);
        const next = text.charCodeAt(rowEnd);
        if (previous >= 0xd800 && previous <= 0xdbff && next >= 0xdc00 && next <= 0xdfff) rowEnd--;
      }
      starts.push(rowStart);
      ends.push(rowEnd);
      states.push(inString ? 1 | (escaped ? 2 : 0) | (stringKey ? 4 : 0) : afterKey ? 8 : literal);

      // Only long logical lines need lexical scanning. Ordinary formatted
      // lines always start outside a string because JSON strings cannot
      // contain a literal newline.
      if (lineEnd - lineStart > jsonRowCharacters) {
        for (let index = rowStart; index < rowEnd; index++) {
          const char = text.charAt(index);
          if (inString) {
            if (escaped) escaped = false;
            else if (char === "\\") escaped = true;
            else if (char === '"') {
              inString = false;
              let next = index + 1;
              while (next < lineEnd && isJsonWhitespace(text.charAt(next))) next++;
              stringKey = text.charAt(next) === ":";
              if (stringKey) {
                afterKey = true;
                for (let row = stringStartRow; row < states.length; row++) states[row] |= 4;
              }
            }
            continue;
          }
          if (afterKey) {
            if (char === ":" || !isJsonWhitespace(char)) afterKey = false;
          }
          if (char === '"') {
            inString = true;
            escaped = false;
            stringKey = false;
            stringStartRow = states.length - 1;
            literal = 0;
          } else if (isJsonWhitespace(char) || char === "," || char === "]" || char === "}") {
            literal = 0;
          } else if (literal === 0) {
            literal = char === "t" || char === "f" ? 32 : char === "n" ? 64 : 16;
          }
        }
      }
      if (rowEnd === lineEnd) break;
      rowStart = rowEnd;
    }

    if (newline < 0) break;
    lineStart = newline + 1;
  }
  return new JsonRowSet(text, starts, ends, states);
}

/** Tokenize one visible row, including a string continued from a prior row. */
export function jsonRowTokens(
  text: string,
  initiallyInString = false,
  initiallyEscaped = false,
  initiallyKey = false,
  initiallyAfterKey = false,
  continuedLiteral?: "json-number" | "json-boolean" | "json-null",
): JsonToken[] {
  const tokens: JsonToken[] = [];
  const literal = /-?(?:0|[1-9]\d*)(?:\.\d+)?(?:[eE][+-]?\d+)?|\btrue\b|\bfalse\b|\bnull\b/y;
  let offset = 0;
  let index = 0;
  let inString = initiallyInString;
  let escaped = initiallyEscaped;

  const push = (end: number, className?: JsonToken["className"]) => {
    if (end <= offset) return;
    const value = text.slice(offset, end);
    const previous = tokens[tokens.length - 1];
    if (previous && previous.className === className) previous.text += value;
    else tokens.push({ text: value, className });
    offset = end;
  };

  if (initiallyAfterKey) {
    while (index < text.length && isJsonWhitespace(text.charAt(index))) index++;
    if (text.charAt(index) === ":") index++;
    push(index, "json-key");
  }
  if (continuedLiteral) {
    while (index < text.length && !/[\s,\]\}]/.test(text.charAt(index))) index++;
    push(index, continuedLiteral);
  }

  while (index < text.length) {
    if (!inString && text.charAt(index) === '"') {
      push(index);
      inString = true;
      escaped = false;
    }
    if (inString) {
      if (!initiallyInString || index > 0) index++;
      while (index < text.length) {
        const char = text.charAt(index);
        if (escaped) escaped = false;
        else if (char === "\\") escaped = true;
        else if (char === '"') break;
        index++;
      }
      if (index === text.length) {
        push(text.length, initiallyKey ? "json-key" : "json-string");
        break;
      }
      index++;
      let end = index;
      while (end < text.length && isJsonWhitespace(text.charAt(end))) end++;
      const key = initiallyKey || text.charAt(end) === ":";
      if (text.charAt(end) === ":") end++;
      push(end, key ? "json-key" : "json-string");
      index = end;
      inString = false;
      escaped = false;
      initiallyInString = false;
      initiallyKey = false;
      continue;
    }

    literal.lastIndex = index;
    const match = literal.exec(text);
    if (match) {
      push(index);
      const value = match[0];
      const className = value === "true" || value === "false"
        ? "json-boolean"
        : value === "null" ? "json-null" : "json-number";
      index += value.length;
      push(index, className);
    } else {
      index++;
    }
  }
  if (offset < text.length) {
    const tail = text.slice(offset);
    const previous = tokens[tokens.length - 1];
    if (previous?.className === "json-number" && /^(?:[eE][+-]?|\.)$/.test(tail)) {
      push(text.length, "json-number");
    } else {
      const partial = /^(\s*)(t|tr|tru|f|fa|fal|fals|n|nu|nul|-)$/.exec(tail);
      if (partial) {
        push(offset + partial[1].length);
        const className = partial[2] === "-" ? "json-number" : partial[2].startsWith("n") ? "json-null" : "json-boolean";
        push(text.length, className);
      } else {
        push(text.length);
      }
    }
  }
  return tokens;
}
