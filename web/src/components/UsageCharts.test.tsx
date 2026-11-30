import "../test/dom";
import { afterEach, beforeEach, describe, expect, mock, test } from "bun:test";
import { render } from "preact";
import { act } from "preact/test-utils";
import type { UsageChart } from "../types";

const constructed = mock((_config: unknown) => undefined);
const destroyed = mock(() => undefined);

class FakeChart {
  static register = mock(() => undefined);
  constructor(_canvas: HTMLCanvasElement, _config: unknown) {
    constructed(_config);
  }
  destroy() {
    destroyed();
  }
}

class FakeScale {}
mock.module("chart.js", () => ({
  Chart: FakeChart,
  BarController: FakeScale,
  BarElement: FakeScale,
  CategoryScale: FakeScale,
  Filler: FakeScale,
  Legend: FakeScale,
  LinearScale: FakeScale,
  LineController: FakeScale,
  LineElement: FakeScale,
  PointElement: FakeScale,
  Tooltip: FakeScale,
}));

function chartData(): UsageChart {
  return {
    labels: ["2026-11-30"],
    calls: [1],
    input: [10],
    output: [5],
    cache: [2],
    uncached: [8],
    first_token: [20],
    output_speed: [3],
  };
}

describe("UsageCharts", () => {
  let container: HTMLDivElement;
  const originalObserver = Object.getOwnPropertyDescriptor(globalThis, "IntersectionObserver");
  const originalMatchMedia = Object.getOwnPropertyDescriptor(window, "matchMedia");

  beforeEach(() => {
    container = document.createElement("div");
    document.body.appendChild(container);
    Object.defineProperty(globalThis, "IntersectionObserver", { configurable: true, value: undefined });
  });

  afterEach(async () => {
    await act(async () => render(null, container));
    container.remove();
    if (originalObserver) Object.defineProperty(globalThis, "IntersectionObserver", originalObserver);
    if (originalMatchMedia) Object.defineProperty(window, "matchMedia", originalMatchMedia);
    constructed.mockClear();
    destroyed.mockClear();
  });

  test("parent renders with unchanged data do not destroy and recreate charts", async () => {
    const { UsageCharts } = await import("./UsageCharts");
    const data = chartData();
    await act(async () => render(<UsageCharts data={data} />, container));
    expect(constructed).toHaveBeenCalledTimes(4);
    expect(container.querySelectorAll("canvas[role='img']")).toHaveLength(4);

    await act(async () => render(<UsageCharts data={data} />, container));
    expect(constructed).toHaveBeenCalledTimes(4);
    expect(destroyed).toHaveBeenCalledTimes(0);

    await act(async () => render(<UsageCharts data={chartData()} />, container));
    expect(destroyed).toHaveBeenCalledTimes(4);
    expect(constructed).toHaveBeenCalledTimes(8);
    await act(async () => render(null, container));
    expect(destroyed).toHaveBeenCalledTimes(8);
  });

  test("empty data renders four friendly states without constructing charts", async () => {
    const { UsageCharts } = await import("./UsageCharts");
    const empty = chartData();
    empty.labels = [];
    empty.calls = [];
    empty.input = [];
    empty.output = [];
    empty.cache = [];
    empty.first_token = [];
    empty.output_speed = [];
    await act(async () => render(<UsageCharts data={empty} />, container));
    expect(constructed).toHaveBeenCalledTimes(0);
    expect(container.querySelectorAll("[data-testid='empty-state']")).toHaveLength(4);
    expect(container.querySelectorAll("canvas")).toHaveLength(4);
  });

  test("reduced motion disables Chart.js animation as well as CSS animation", async () => {
    Object.defineProperty(window, "matchMedia", {
      configurable: true,
      value: mock((query: string) => ({
        matches: query.includes("prefers-reduced-motion"),
        media: query,
        addEventListener: mock(() => undefined),
        removeEventListener: mock(() => undefined),
      })),
    });
    const { UsageCharts } = await import("./UsageCharts");
    await act(async () => render(<UsageCharts data={chartData()} />, container));
    expect(constructed).toHaveBeenCalledTimes(4);
    for (const call of constructed.mock.calls) {
      const config = call[0] as { options?: { animation?: unknown } };
      expect(config.options?.animation).toBe(false);
    }
  });

  test("chart construction is deferred until panels approach the viewport", async () => {
    const observers: IntersectionObserverCallback[] = [];
    class Observer {
      constructor(callback: IntersectionObserverCallback) { observers.push(callback); }
      observe() {}
      disconnect() {}
    }
    Object.defineProperty(globalThis, "IntersectionObserver", { configurable: true, value: Observer });
    const { UsageCharts } = await import("./UsageCharts");
    await act(async () => render(<UsageCharts data={chartData()} />, container));
    expect(constructed).toHaveBeenCalledTimes(0);
    expect(observers).toHaveLength(4);
    await act(async () => {
      for (const callback of observers) callback([{ isIntersecting: true } as IntersectionObserverEntry], {} as IntersectionObserver);
    });
    expect(constructed).toHaveBeenCalledTimes(4);
  });
});
