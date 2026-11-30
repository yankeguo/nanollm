import "../test/dom";
import { afterEach, describe, expect, mock, test } from "bun:test";
import { render } from "preact";
import { act } from "preact/test-utils";
import type { UsageChart } from "../types";

const constructed = mock(() => undefined);
const destroyed = mock(() => undefined);

class FakeChart {
  static defaults = { color: "", borderColor: "" };
  constructor(_canvas: HTMLCanvasElement, _config: unknown) {
    constructed();
  }
  destroy() {
    destroyed();
  }
}

mock.module("chart.js/auto", () => ({ default: FakeChart }));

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
  afterEach(() => {
    document.body.innerHTML = "";
    constructed.mockClear();
    destroyed.mockClear();
  });

  test("parent renders with unchanged data do not destroy and recreate charts", async () => {
    const { UsageCharts } = await import("./UsageCharts");
    const data = chartData();
    const container = document.createElement("div");
    document.body.appendChild(container);
    await act(async () => render(<UsageCharts data={data} />, container));
    expect(constructed).toHaveBeenCalledTimes(4);

    await act(async () => render(<UsageCharts data={data} />, container));
    expect(constructed).toHaveBeenCalledTimes(4);
    expect(destroyed).toHaveBeenCalledTimes(0);

    await act(async () => render(<UsageCharts data={chartData()} />, container));
    expect(destroyed).toHaveBeenCalledTimes(4);
    expect(constructed).toHaveBeenCalledTimes(8);
    await act(async () => render(null, container));
    expect(destroyed).toHaveBeenCalledTimes(8);
  });
});
