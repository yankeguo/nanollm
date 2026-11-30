import "../test/dom";
import { afterEach, describe, expect, test } from "bun:test";
import { render } from "preact";
import { TokenBar } from "../components/TokenBar";
import { callErrorClass, formatMs, formatNum, formatSpeed, LocalTime, statusClass } from "./format";

describe("formatNum", () => {
  const cases = [
    { name: "zero", value: 0, want: "0" },
    { name: "below one thousand", value: 999, want: "999" },
    { name: "one thousand", value: 1000, want: "1,000" },
    { name: "millions", value: 1234567, want: "1,234,567" },
    { name: "negative", value: -1234, want: "-1,234" },
    { name: "truncates positive fractions", value: 1234.9, want: "1,234" },
    { name: "truncates negative fractions toward zero", value: -1234.9, want: "-1,234" },
  ];

  for (const { name, value, want } of cases) {
    test(name, () => expect(formatNum(value)).toBe(want));
  }
});

describe("formatMs", () => {
  const cases = [
    { name: "zero is unavailable", value: 0, want: "—" },
    { name: "negative is unavailable", value: -1, want: "—" },
    { name: "milliseconds", value: 999, want: "999ms" },
    { name: "truncates fractional milliseconds", value: 999.9, want: "999ms" },
    { name: "one second", value: 1000, want: "1.00s" },
    { name: "fractional seconds", value: 1234, want: "1.23s" },
    { name: "keeps two decimal places", value: 1500, want: "1.50s" },
  ];

  for (const { name, value, want } of cases) {
    test(name, () => expect(formatMs(value)).toBe(want));
  }
});

describe("formatSpeed", () => {
  const cases = [
    { name: "zero is unavailable", value: 0, want: "—" },
    { name: "negative is unavailable", value: -1, want: "—" },
    { name: "keeps one decimal place", value: 12, want: "12.0 tok/s" },
    { name: "rounds to one decimal place", value: 12.36, want: "12.4 tok/s" },
  ];

  for (const { name, value, want } of cases) {
    test(name, () => expect(formatSpeed(value)).toBe(want));
  }
});

describe("statusClass", () => {
  const cases = [
    { name: "no response", status: 0, want: "badge-muted" },
    { name: "200", status: 200, want: "badge-ok" },
    { name: "204", status: 204, want: "badge-ok" },
    { name: "last 2xx", status: 299, want: "badge-ok" },
    { name: "below 2xx", status: 199, want: "badge-err" },
    { name: "300", status: 300, want: "badge-err" },
    { name: "client error", status: 404, want: "badge-err" },
    { name: "server error", status: 500, want: "badge-err" },
  ];

  for (const { name, status, want } of cases) {
    test(name, () => expect(statusClass(status)).toBe(want));
  }
});

describe("callErrorClass", () => {
  const cases = [
    { name: "no error", status: 200, error: "", want: "" },
    { name: "canceled after 2xx", status: 200, error: "canceled", want: "text-zinc-500" },
    { name: "canceled after last 2xx", status: 299, error: "canceled", want: "text-zinc-500" },
    { name: "canceled without response", status: 0, error: "canceled", want: "text-red-400" },
    { name: "canceled after non-2xx", status: 300, error: "canceled", want: "text-red-400" },
    { name: "upstream error after 2xx", status: 200, error: "upstream status 502", want: "text-red-400" },
  ];

  for (const { name, status, error, want } of cases) {
    test(name, () => expect(callErrorClass(status, error)).toBe(want));
  }
});

describe("LocalTime", () => {
  test("midnight stays at 00 on ICU implementations that map hour12 false to h24", () => {
    const OriginalDateTimeFormat = Intl.DateTimeFormat;
    class LegacyMidnightDateTimeFormat extends OriginalDateTimeFormat {
      constructor(locales?: Intl.LocalesArgument, options?: Intl.DateTimeFormatOptions) {
        if (options?.hour12 === false && options.hourCycle === undefined) {
          const { hour12: _hour12, ...rest } = options;
          super(locales, { ...rest, hourCycle: "h24" });
        } else {
          super(locales, options);
        }
      }
    }
    Intl.DateTimeFormat = LegacyMidnightDateTimeFormat as unknown as typeof Intl.DateTimeFormat;
    const container = document.createElement("div");
    document.body.appendChild(container);
    try {
      const localMidnight = new Date(2026, 0, 1, 0, 0, 0);
      render(LocalTime({ value: localMidnight.toISOString() }), container);
      expect(container.textContent).toContain("00:00:00");
      expect(container.textContent).not.toContain("24:00:00");
    } finally {
      Intl.DateTimeFormat = OriginalDateTimeFormat;
      render(null, container);
      container.remove();
    }
  });
});

describe("TokenBar", () => {
  let container: HTMLDivElement | undefined;

  afterEach(() => {
    if (container) {
      render(null, container);
      container.remove();
      container = undefined;
    }
  });

  const cases = [
    { name: "zero input", input: 0, cache: 0, width: "0%", caption: "0 cached · 0%" },
    { name: "half cached", input: 2000, cache: 1000, width: "50%", caption: "1,000 cached · 50%" },
    { name: "all cached", input: 1234, cache: 1234, width: "100%", caption: "1,234 cached · 100%" },
    { name: "cache over input clamps", input: 100, cache: 250, width: "100%", caption: "250 cached · 100%" },
    { name: "negative input", input: -10, cache: 5, width: "0%", caption: "5 cached · 0%" },
    { name: "negative cache clamps", input: 100, cache: -5, width: "0%", caption: "-5 cached · 0%" },
  ];

  for (const { name, input, cache, width, caption } of cases) {
    test(name, () => {
      container = document.createElement("div");
      document.body.appendChild(container);
      render(TokenBar({ input, cache }), container);
      expect(container.querySelector<HTMLElement>(".inbar i")?.style.width).toBe(width);
      expect(container.querySelector(".sub")?.textContent).toBe(caption);
    });
  }
});
