import "../test/dom";
import { afterEach, beforeEach, describe, expect, mock, test } from "bun:test";
import { render } from "preact";
import { act } from "preact/test-utils";
import { testFilter } from "../test/fixtures";
import { Filters, WindowFilter, filterURL } from "./Filters";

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
        filter: { ...testFilter, range: "7d", tz: "America/New_York", tz_explicit: true },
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

describe("WindowFilter segmented control", () => {
  let container: HTMLDivElement;

  beforeEach(() => {
    container = document.createElement("div");
    document.body.appendChild(container);
  });

  afterEach(async () => {
    await act(async () => render(null, container));
    container.remove();
  });

  const mount = async (navigate: (url: string) => void, range = "7d", action: "/usage" | "/calls" = "/usage", patch: Partial<typeof testFilter> = {}) => {
    const filter = { ...testFilter, ...patch, action, range, range_options: ["all", "24h", "7d", "30d", "90d", "custom"] };
    await act(async () => render(<><WindowFilter filter={filter} onNavigate={navigate} /><Filters filter={filter} onNavigate={navigate} /></>, container));
  };

  test("the shared 7d default has no active count or Reset button on either page", async () => {
    const navigate = mock(() => undefined);
    for (const action of ["/usage", "/calls"] as const) {
      await mount(navigate, "7d", action);
      expect(container.querySelector(".filter-chip")).toBeNull();
      expect(Array.from(container.querySelectorAll("button")).some((button) => button.textContent?.includes("Reset"))).toBe(false);
    }
    await mount(navigate, "30d", "/calls");
    expect(container.querySelector(".filter-chip")?.textContent).toBe("1 active");
    expect(Array.from(container.querySelectorAll("button")).some((button) => button.textContent?.includes("Reset"))).toBe(true);
  });

  test("keeps active status in Dimensions without changing the Window DOM", async () => {
    const navigate = mock(() => undefined);
    for (const action of ["/usage", "/calls"] as const) {
      await mount(navigate, "7d", action);
      const baseline = container.querySelector(".window-filter")!.outerHTML;
      const group = container.querySelector("[role='radiogroup'][aria-label='Time range']")!;
      expect(group.parentElement?.getAttribute("data-testid")).toBe("window-filter-controls");
      expect(group.parentElement?.querySelector(".filter-chip")).toBeNull();

      await mount(navigate, "7d", action, { model: "fast" });
      expect(container.querySelector(".filter-chip")?.textContent).toBe("1 active");
      expect(container.querySelector(".window-filter")!.outerHTML).toBe(baseline);
      expect(container.querySelector(".window-filter")!.querySelector(".filter-chip")).toBeNull();
      expect(Array.from(container.querySelector(".window-filter")!.querySelectorAll("button")).some((button) => button.textContent?.includes("Reset"))).toBe(false);
      const status = container.querySelector("[data-testid='filter-status']");
      expect(status).not.toBeNull();
      expect(container.querySelector("section[aria-label='Dashboard filters']")!.contains(status)).toBe(true);

      await mount(navigate, "30d", action, { model: "fast" });
      expect(container.querySelector(".filter-chip")?.textContent).toBe("2 active");
      const reset = Array.from(container.querySelectorAll<HTMLButtonElement>("button")).find((button) => button.textContent?.includes("Reset"))!;
      await act(async () => reset.click());
      expect(navigate).toHaveBeenLastCalledWith(action);
    }
  });

  test("renders an accessible radio group and navigates on preset selection", async () => {
    const navigate = mock(() => undefined);
    await mount(navigate);
    const group = container.querySelector("[role='radiogroup'][aria-label='Time range']");
    expect(group).not.toBeNull();
    const radios = container.querySelectorAll<HTMLButtonElement>("[role='radio']");
    expect(radios).toHaveLength(6);
    expect(container.querySelector("button[role='radio'][aria-checked='true']")?.textContent).toBe("7d");
    expect(Array.from(radios).filter((radio) => radio.tabIndex === 0)).toHaveLength(1);

    const thirty = Array.from(radios).find((radio) => radio.textContent === "30d")!;
    await act(async () => thirty.click());
    expect(navigate).toHaveBeenCalledTimes(1);
    expect(navigate).toHaveBeenCalledWith("/usage?range=30d");
    expect(thirty.getAttribute("aria-checked")).toBe("true");
    expect(container.querySelectorAll("[aria-checked='true']")).toHaveLength(1);
  });

  test("custom selection reveals datetime and timezone fields without navigating", async () => {
    const navigate = mock(() => undefined);
    await mount(navigate);
    expect(container.querySelector("form.rangefilter")).toBeNull();
    const custom = Array.from(container.querySelectorAll<HTMLButtonElement>("[role='radio']")).find((radio) => radio.textContent === "Custom")!;
    await act(async () => custom.click());
    expect(custom.getAttribute("aria-checked")).toBe("true");
    expect(container.querySelector("form.rangefilter[aria-label='Custom time range']")).not.toBeNull();
    expect(container.querySelector("input[type='datetime-local'][aria-label='From']")).not.toBeNull();
    expect(container.querySelector("input[type='datetime-local'][aria-label='To']")).not.toBeNull();
    expect(container.querySelector("select[aria-label='Timezone']")).not.toBeNull();
    expect(container.querySelector("button[type='submit']")?.textContent).toContain("Apply");
    expect(navigate).toHaveBeenCalledTimes(0);

    await mount(navigate, "custom");
    expect(container.querySelector(".filter-chip")?.textContent).toBe("1 active");
    expect(container.querySelector(".window-filter")!.querySelector(".filter-chip")).toBeNull();
    expect(container.querySelector("form.rangefilter")!.className).toContain("sm:z-10");
  });

  test("arrow, Home, and End keys move and select radio options with active filters", async () => {
    const navigate = mock(() => undefined);
    await mount(navigate, "7d", "/usage", { model: "fast" });
    expect(container.querySelector(".filter-chip")?.textContent).toBe("1 active");
    const seven = Array.from(container.querySelectorAll<HTMLButtonElement>("[role='radio']")).find((radio) => radio.textContent === "7d")!;
    await act(async () => {
      seven.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowRight", bubbles: true, cancelable: true }));
    });
    expect(navigate).toHaveBeenLastCalledWith("/usage?range=30d&model=fast");
    expect(document.activeElement?.textContent).toBe("30d");
    await act(async () => {
      document.activeElement!.dispatchEvent(new KeyboardEvent("keydown", { key: "End", bubbles: true, cancelable: true }));
    });
    expect(document.activeElement?.textContent).toBe("Custom");
    expect(container.querySelector("form.rangefilter")).not.toBeNull();
    expect(navigate).toHaveBeenCalledTimes(1);
    await act(async () => {
      document.activeElement!.dispatchEvent(new KeyboardEvent("keydown", { key: "Home", bubbles: true, cancelable: true }));
    });
    expect(document.activeElement?.textContent).toBe("All");
    expect(navigate).toHaveBeenLastCalledWith("/usage?range=all&model=fast");
    expect(container.querySelectorAll("button[role='radio'][tabindex='0']")).toHaveLength(1);
    await act(async () => {
      document.activeElement!.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowLeft", bubbles: true, cancelable: true }));
    });
    expect(document.activeElement?.textContent).toBe("Custom");
    expect(container.querySelector("button[role='radio'][aria-checked='true']")?.textContent).toBe("Custom");
    expect(container.querySelectorAll("button[role='radio'][tabindex='0']")).toHaveLength(1);
    expect(navigate).toHaveBeenCalledTimes(2);
  });

  test("changing timezone converts edited from/to values instead of resetting to server props", async () => {
    const navigate = mock(() => undefined);
    await mount(navigate, "custom", "/usage", {
      tz: "Asia/Shanghai",
      tz_explicit: true,
      from_rfc: "2026-01-01T00:00:00Z",
      to_rfc: "2026-01-02T00:00:00Z",
    });
    const fromInput = container.querySelector<HTMLInputElement>("input[aria-label='From']")!;
    const toInput = container.querySelector<HTMLInputElement>("input[aria-label='To']")!;
    const tzSelect = container.querySelector<HTMLSelectElement>("select[aria-label='Timezone']")!;
    await act(async () => {
      fromInput.value = "2026-06-01T12:00";
      fromInput.dispatchEvent(new Event("input", { bubbles: true }));
      toInput.value = "2026-06-02T12:00";
      toInput.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await act(async () => {
      tzSelect.value = "UTC";
      tzSelect.dispatchEvent(new Event("change", { bubbles: true }));
    });
    expect(fromInput.value).toBe("2026-06-01T04:00");
    expect(toInput.value).toBe("2026-06-02T04:00");
  });
});
