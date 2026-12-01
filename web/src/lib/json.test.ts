import { describe, expect, test } from "bun:test";
import { formatJson, jsonRowCharacters, jsonRows, jsonRowTokens } from "./json";

describe("formatted JSON virtual rows", () => {
  test("preserves every character and tokenizes visible rows by JSON token type", () => {
    const formatted = JSON.stringify({ message: "hello", count: -1.25e2, ok: true, missing: null, items: [1, false] }, null, 2);
    const rows = jsonRows(formatted).slice(0, 100);
    expect(rows.map((row) => row.text).join("")).toBe(formatted.replace(/\n/g, ""));
    for (const row of rows) {
      expect(jsonRowTokens(row.text, row.inString, row.escaped, row.isKey, row.afterKey, row.literal).map((token) => token.text).join("")).toBe(row.text);
    }
    const classes = new Set(rows.flatMap((row) => jsonRowTokens(row.text, row.inString, row.escaped, row.isKey, row.afterKey, row.literal).map((token) => token.className)));
    expect(classes).toEqual(new Set(["json-key", "json-string", "json-number", "json-boolean", "json-null", undefined]));
  });

  test("continues syntax highlighting across chunks of one long string", () => {
    const value = "x".repeat(jsonRowCharacters * 2 + 17) + "😀tail";
    const rowSet = jsonRows(JSON.stringify(value, null, 2));
    expect(rowSet.length).toBe(3);
    const rows = rowSet.slice(0, rowSet.length);
    expect(rows.map((row) => row.text).join("")).toBe(JSON.stringify(value));
    expect(rows[0]?.inString).toBe(false);
    expect(rows[1]?.inString).toBe(true);
    expect(rows[2]?.inString).toBe(true);
    expect(rows.flatMap((row) => jsonRowTokens(row.text, row.inString, row.escaped, row.isKey, row.afterKey, row.literal)).every((token) => token.className === "json-string")).toBe(true);
    expect(rows.some((row) => row.text.includes("😀"))).toBe(true);
    expect(rows.map((row) => row.text).join("")).not.toContain("�");
  });

  test("handles escaped quotes and backslashes at chunk boundaries", () => {
    const value = `${"a".repeat(jsonRowCharacters - 2)}\\"quoted\\"${"b".repeat(jsonRowCharacters)}`;
    const rowSet = jsonRows(JSON.stringify(value, null, 2));
    const rows = rowSet.slice(0, rowSet.length);
    expect(rows.map((row) => row.text).join("")).toBe(JSON.stringify(value));
    for (const row of rows) {
      const tokens = jsonRowTokens(row.text, row.inString, row.escaped, row.isKey, row.afterKey, row.literal);
      expect(tokens.map((token) => token.text).join("")).toBe(row.text);
      expect(tokens.every((token) => token.className === "json-string")).toBe(true);
    }
  });

  test("formats without changing number lexemes, duplicate keys, or string escapes", () => {
    const raw = '{"a":9007199254740993,"a":1e400,"s":"\\u0061\\n","nested":[true,false,null,{}]}';
    const formatted = formatJson(raw);
    expect(formatted).toContain('"a": 9007199254740993');
    expect(formatted).toContain('"a": 1e400');
    expect(formatted).toContain('"s": "\\u0061\\n"');
    expect(formatted.match(/"a":/g)).toHaveLength(2);
    expect(formatted).toContain('"nested": [\n    true,\n    false,\n    null,\n    {}\n  ]');
  });

  test("does not split a surrogate pair between visual rows", () => {
    const raw = JSON.stringify("x".repeat(jsonRowCharacters - 2) + "😀tail");
    const rows = jsonRows(raw).slice(0, 3);
    expect(rows[0]?.text.endsWith("x")).toBe(true);
    expect(rows[1]?.text.startsWith("😀")).toBe(true);
    expect(rows.map((row) => row.text).join("")).toBe(raw);
  });

  test("keeps long keys and primitive literals highlighted across chunks", () => {
    const key = "k".repeat(jsonRowCharacters + 20);
    const keyRows = jsonRows(formatJson(`{"${key}":true}`)).slice(0, 4);
    const keyClasses = keyRows.flatMap((row) => jsonRowTokens(row.text, row.inString, row.escaped, row.isKey, row.afterKey, row.literal))
      .filter((token) => token.text.trim() && !token.text.includes("{") && !token.text.includes("true") && !token.text.includes("}"))
      .map((token) => token.className);
    expect(keyClasses.every((className) => className === "json-key")).toBe(true);

    const number = "9".repeat(jsonRowCharacters * 2 + 31);
    const numberRows = jsonRows(number).slice(0, 3);
    for (const row of numberRows) {
      const tokens = jsonRowTokens(row.text, row.inString, row.escaped, row.isKey, row.afterKey, row.literal);
      expect(tokens.every((token) => token.className === "json-number")).toBe(true);
    }
    expect(jsonRowTokens("1e").every((token) => token.className === "json-number")).toBe(true);
    expect(jsonRowTokens("1e+").every((token) => token.className === "json-number")).toBe(true);
    expect(jsonRowTokens("tr").every((token) => token.className === "json-boolean")).toBe(true);
    expect(jsonRowTokens("nu").every((token) => token.className === "json-null")).toBe(true);
  });
});
