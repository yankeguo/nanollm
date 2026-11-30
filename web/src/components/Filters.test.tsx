import { describe, expect, test } from "bun:test";
import { testFilter } from "../test/fixtures";
import { filterURL } from "./Filters";

describe("filterURL timezone round trips", () => {
  test("switching from custom to a preset keeps the explicit non-UTC zone and drops custom endpoints", () => {
    const custom = {
      ...testFilter,
      action: "/usage" as const,
      range: "custom",
      tz: "Asia/Shanghai",
      tz_explicit: true,
      from_rfc: "2026-01-01T00:00:00Z",
      to_rfc: "2026-01-02T00:00:00Z",
      model: "fast",
    };
    const customURL = new URL(filterURL(custom), "https://admin.example.com");
    expect(customURL.searchParams.get("tz")).toBe("Asia/Shanghai");
    expect(customURL.searchParams.get("from")).toBe("2026-01-01T00:00:00Z");

    const presetURL = new URL(
      filterURL(custom, {
        range: "30d",
        from_rfc: "",
        to_rfc: "",
      }),
      "https://admin.example.com",
    );
    expect(presetURL.pathname).toBe("/usage");
    expect(presetURL.searchParams.get("range")).toBe("30d");
    expect(presetURL.searchParams.get("tz")).toBe("Asia/Shanghai");
    expect(presetURL.searchParams.get("from")).toBeNull();
    expect(presetURL.searchParams.get("to")).toBeNull();
    expect(presetURL.searchParams.get("model")).toBe("fast");
  });

  test("preset and custom URLs follow Go values for non-UTC and UTC zones", () => {
    const cases = [
      {
        name: "usage default preset keeps non-UTC",
        filter: { ...testFilter, action: "/usage" as const, range: "7d", tz: "Asia/Shanghai", tz_explicit: true },
        range: null,
        tz: "Asia/Shanghai",
      },
      {
        name: "calls default preset keeps non-UTC",
        filter: { ...testFilter, range: "30d", tz: "America/New_York", tz_explicit: true },
        range: null,
        tz: "America/New_York",
      },
      {
        name: "custom UTC omits the default zone",
        filter: {
          ...testFilter,
          action: "/usage" as const,
          range: "custom",
          tz: "UTC",
          from_rfc: "2026-01-01T00:00:00Z",
          to_rfc: "2026-01-02T00:00:00Z",
        },
        range: "custom",
        tz: null,
      },
      {
        name: "preset UTC omits the default zone",
        filter: { ...testFilter, action: "/usage" as const, range: "24h", tz: "UTC" },
        range: "24h",
        tz: null,
      },
    ];
    for (const item of cases) {
      const url = new URL(filterURL(item.filter), "https://admin.example.com");
      expect(url.searchParams.get("range"), item.name).toBe(item.range);
      expect(url.searchParams.get("tz"), item.name).toBe(item.tz);
    }
  });
});
