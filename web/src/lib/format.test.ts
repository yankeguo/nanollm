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
    { name: "canceled after 2xx", status: 200, error: "canceled", want: "text-fg-subtle" },
    { name: "canceled after last 2xx", status: 299, error: "canceled", want: "text-fg-subtle" },
    { name: "canceled without response", status: 0, error: "canceled", want: "text-danger" },
    { name: "canceled after non-2xx", status: 300, error: "canceled", want: "text-danger" },
    { name: "upstream error after 2xx", status: 200, error: "upstream status 502", want: "text-danger" },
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
    { name: "zero input", input: 0, cache: 0, width: null, caption: "0 cached · 0%" },
    { name: "half cached", input: 2000, cache: 1000, width: "50%", caption: "1,000 cached · 50%" },
    { name: "all cached", input: 1234, cache: 1234, width: "100%", caption: "1,234 cached · 100%" },
    { name: "cache over input clamps", input: 100, cache: 250, width: "100%", caption: "250 cached · 100%" },
    { name: "negative input", input: -10, cache: 5, width: null, caption: "5 cached · 0%" },
    { name: "negative cache clamps", input: 100, cache: -5, width: null, caption: "-5 cached · 0%" },
  ];

  for (const { name, input, cache, width, caption } of cases) {
    test(name, () => {
      container = document.createElement("div");
      document.body.appendChild(container);
      render(TokenBar({ input, cache }), container);
      const segment = container.querySelector<HTMLElement>(".inbar-cache");
      if (width === null) expect(segment).toBeNull();
      else expect(segment?.style.width).toBe(width);
      expect(container.querySelector(".sub")?.textContent).toBe(caption);
    });
  }

  test("compact bar colors cached and uncached segments with accurate labels and titles", () => {
    container = document.createElement("div");
    document.body.appendChild(container);
    render(TokenBar({ input: 100, cache: 62 }), container);
    expect(container.querySelector<HTMLElement>(".inbar-cache")?.style.width).toBe("62%");
    expect(container.querySelector<HTMLElement>(".inbar-uncached")?.style.width).toBe("38%");
    expect(container.querySelector(".inbar-cache")?.getAttribute("title")).toBe("Cached input: 62 (62%)");
    expect(container.querySelector(".inbar-uncached")?.getAttribute("title")).toBe("Uncached input: 38 (38%)");
    const bar = container.querySelector(".inbar");
    expect(bar?.getAttribute("role")).toBe("img");
    expect(bar?.getAttribute("aria-label")).toBe("62 cached (62%), 38 uncached (38%) of 100 input tokens");
    expect(bar?.getAttribute("title")).toBe(bar?.getAttribute("aria-label"));
  });

  test("compact bar owns right alignment while the full bar owns the composition layout", () => {
    container = document.createElement("div");
    document.body.appendChild(container);
    render(TokenBar({ input: 100, cache: 62 }), container);
    const bar = container.querySelector(".inbar");
    const compact = bar?.parentElement;
    expect(compact?.classList.contains("flex")).toBe(true);
    expect(compact?.classList.contains("flex-col")).toBe(true);
    expect(compact?.classList.contains("items-end")).toBe(true);
    expect(compact?.querySelector(":scope > .sub")).not.toBeNull();

    render(TokenBar({ input: 100, cache: 62, output: 38 }), container);
    const full = container.querySelector(".token-composition");
    expect(full?.classList.contains("token-composition")).toBe(true);
    expect(full?.classList.contains("items-end")).toBe(false);
    expect(full?.querySelector("ul[aria-label='Token breakdown']")?.classList.contains("justify-end")).toBe(false);
    expect(full?.textContent).toContain("138 total tokens");
  });

  test("full bar preserves total-normalized widths and shows input/output percentages", () => {
    container = document.createElement("div");
    document.body.appendChild(container);
    render(TokenBar({ input: 100, cache: 62, output: 38 }), container);
    expect(container.querySelector<HTMLElement>(".tokenbar-cache")?.style.width).toBe(`${(62 / 138) * 100}%`);
    expect(container.querySelector<HTMLElement>(".tokenbar-uncached")?.style.width).toBe(`${(38 / 138) * 100}%`);
    expect(container.querySelector<HTMLElement>(".tokenbar-output")?.style.width).toBe(`${(38 / 138) * 100}%`);
    const legend = container.querySelector("ul[aria-label='Token breakdown']");
    expect(legend?.textContent).toContain("Cached input62");
    expect(legend?.textContent).toContain("62% of input");
    expect(legend?.textContent).toContain("Uncached input38");
    expect(legend?.textContent).toContain("38% of input");
    expect(legend?.querySelector(".token-legend-output")?.textContent).toBe("Output share27%of total tokens");
    const bar = container.querySelector(".tokenbar");
    expect(bar?.getAttribute("role")).toBe("img");
    expect(bar?.getAttribute("title")).toBe(bar?.getAttribute("aria-label"));
    expect(bar?.getAttribute("aria-label")).toContain("62 cached (62% of input)");
    expect(bar?.getAttribute("aria-label")).toContain("38 uncached input (38% of input)");
    expect(bar?.getAttribute("aria-label")).toContain("38 output (27% of 138 total tokens)");
  });

  test("full bar omits zero-value segments without removing their legend values", () => {
    container = document.createElement("div");
    document.body.appendChild(container);
    render(TokenBar({ input: 100, cache: 0, output: 20 }), container);
    expect(container.querySelector(".tokenbar-cache")).toBeNull();
    expect(container.querySelector(".tokenbar-uncached")).not.toBeNull();
    expect(container.querySelector(".tokenbar-output")).not.toBeNull();
    expect(container.querySelector("ul")?.textContent).toContain("Cached input0");
    expect(container.querySelector("ul")?.textContent).toContain("0% of input");
  });
});
