import "../test/dom";
import { afterEach, beforeEach, describe, expect, test } from "bun:test";
import { render } from "preact";
import { act } from "preact/test-utils";
import { StreamView } from "./StreamView";

// happy-dom serializes a 3rem inline max-height as 48px.
const collapsedMaxHeights = ["3rem", "48px"];

function responseEvent(type: string, detail: string, metadata = ""): string {
  return `${metadata}data: ${JSON.stringify({ type, detail })}\n\n`;
}

function hasGradient(card: HTMLElement): boolean {
  return [card, ...card.querySelectorAll<HTMLElement>("*")].some((element) => (
    element.className.includes("gradient")
    || element.style.background.includes("gradient")
    || element.style.backgroundImage.includes("gradient")
    || element.style.maskImage.includes("gradient")
    || element.style.getPropertyValue("-webkit-mask-image").includes("gradient")
  ));
}

describe("StreamView compact control events", () => {
  let container: HTMLDivElement;

  beforeEach(() => {
    container = document.createElement("div");
    document.body.appendChild(container);
  });

  afterEach(async () => {
    await act(async () => render(null, container));
    container.remove();
  });

  async function mount(text: string) {
    await act(async () => render(<StreamView text={text} mode="sse" />, container));
  }

  function cards(): HTMLElement[] {
    return [...container.querySelectorAll<HTMLElement>("[data-testid='stream-event']")];
  }

  function dataNode(card: HTMLElement): HTMLElement {
    return card.querySelector<HTMLElement>("[data-testid='stream-event-data']")!;
  }

  function toggle(card: HTMLElement): HTMLButtonElement {
    return card.querySelector<HTMLButtonElement>("[data-testid='stream-event-toggle']")!;
  }

  async function click(button: HTMLButtonElement) {
    await act(async () => button.click());
  }

  test("renders one badge when the event name is the type and keeps other metadata", async () => {
    const payload = JSON.stringify({ type: "response.created", detail: "created" });
    const metadata = "event: response.created\nid: evt_123\nretry: 1500\n";
    await mount(`${metadata}data: ${payload}\n\n`);

    expect(cards()).toHaveLength(1);
    const card = cards()[0]!;
    const header = card.querySelector<HTMLElement>("[data-testid='stream-event-header']");
    const data = dataNode(card);
    expect(header).not.toBeNull();
    const dataBlock = data.parentElement;
    expect(dataBlock?.parentElement).toBe(header!.parentElement);
    expect(dataBlock?.previousElementSibling).toBe(header);
    expect(header!.contains(data)).toBe(false);

    const badges = [...header!.querySelectorAll(".badge")];
    expect(badges.map((badge) => badge.textContent)).toEqual([
      "response.created",
      "id: evt_123",
      "retry: 1500",
    ]);
    expect(header!.querySelectorAll("[data-testid='stream-event-type']")).toHaveLength(1);
    expect(header!.textContent).not.toContain("event: response.created");
    expect(data.textContent).toBe(payload);
  });

  test("keeps distinct event and type badges to preserve the raw protocol name", async () => {
    await mount("event: response.created\ndata: {\"type\":\"response.in_progress\"}\n\n");

    const header = cards()[0]!.querySelector<HTMLElement>("[data-testid='stream-event-header']")!;
    expect([...header.querySelectorAll(".badge")].map((badge) => badge.textContent)).toEqual([
      "response.in_progress",
      "event: response.created",
    ]);
  });

  test("renders only the type badge when the event field is absent", async () => {
    await mount("data: {\"type\":\"response.created\"}\n\n");

    const header = cards()[0]!.querySelector<HTMLElement>("[data-testid='stream-event-header']")!;
    expect([...header.querySelectorAll(".badge")].map((badge) => badge.textContent)).toEqual([
      "response.created",
    ]);
  });

  test("keeps long control data monospace and readably wrapped without truncation", async () => {
    const text = responseEvent("response.completed", "x".repeat(200));
    await mount(text);

    const data = dataNode(cards()[0]!);
    expect(data.classList.contains("font-mono")).toBe(true);
    expect(data.classList.contains("whitespace-pre-wrap")).toBe(true);
    expect(data.classList.contains("break-words")).toBe(true);
    expect(data.classList.contains("truncate")).toBe(false);
    expect(getComputedStyle(data).textOverflow).not.toBe("ellipsis");
    expect(data.querySelector(".truncate")).toBeNull();
    expect(data.style.whiteSpace === "pre-wrap" || data.classList.contains("whitespace-pre-wrap")).toBe(true);
    expect(
      data.style.overflowWrap === "break-word"
      || data.style.overflowWrap === "anywhere"
      || data.style.wordBreak === "break-word"
      || data.classList.contains("break-words"),
    ).toBe(true);
  });

  test("collapses long data by default and toggles between expanded and collapsed", async () => {
    const payload = JSON.stringify({ type: "response.completed", detail: "long-".repeat(40) });
    expect(payload.length).toBeGreaterThan(160);
    await mount(`data: ${payload}\n\n`);

    const card = cards()[0]!;
    const data = dataNode(card);
    const button = toggle(card);
    expect(button.textContent).toBe("Expand");
    expect(collapsedMaxHeights).toContain(data.style.maxHeight);
    expect(data.style.overflow === "hidden" || data.classList.contains("overflow-hidden")).toBe(true);
    expect(hasGradient(card)).toBe(true);

    await click(button);
    expect(button.textContent).toBe("Collapse");
    expect(data.style.maxHeight).toBe("none");
    expect(data.textContent).toBe(payload);
    expect(hasGradient(card)).toBe(false);

    await click(button);
    expect(button.textContent).toBe("Expand");
    expect(collapsedMaxHeights).toContain(data.style.maxHeight);
    expect(data.style.overflow === "hidden" || data.classList.contains("overflow-hidden")).toBe(true);
    expect(hasGradient(card)).toBe(true);
  });

  test("does not render a toggle for short data", async () => {
    const payload = JSON.stringify({ type: "response.created", detail: "short" });
    expect(payload.length).toBeLessThanOrEqual(160);
    await mount(`data: ${payload}\n\n`);

    const card = cards()[0]!;
    expect(dataNode(card).textContent).toBe(payload);
    expect(card.querySelector("[data-testid='stream-event-toggle']")).toBeNull();
  });

  test("tracks expansion independently for each control event", async () => {
    const firstPayload = JSON.stringify({ type: "response.created", detail: "a".repeat(180) });
    const secondPayload = JSON.stringify({ type: "response.completed", detail: "b".repeat(180) });
    expect(firstPayload.length).toBeGreaterThan(160);
    expect(secondPayload.length).toBeGreaterThan(160);
    await mount(`data: ${firstPayload}\n\ndata: ${secondPayload}\n\n`);

    const originalCards = cards();
    const [first, second] = originalCards;
    expect(first).toBeDefined();
    expect(second).toBeDefined();
    expect(dataNode(first!).textContent).toBe(firstPayload);
    expect(dataNode(second!).textContent).toBe(secondPayload);

    await click(toggle(first!));
    expect(toggle(first!).textContent).toBe("Collapse");
    expect(dataNode(first!).style.maxHeight).toBe("none");
    expect(toggle(second!).textContent).toBe("Expand");
    expect(collapsedMaxHeights).toContain(dataNode(second!).style.maxHeight);

    await click(toggle(second!));
    expect(dataNode(first!).style.maxHeight).toBe("none");
    expect(dataNode(second!).style.maxHeight).toBe("none");

    await click(toggle(first!));
    expect(toggle(first!).textContent).toBe("Expand");
    expect(collapsedMaxHeights).toContain(dataNode(first!).style.maxHeight);
    expect(toggle(second!).textContent).toBe("Collapse");
    expect(dataNode(second!).style.maxHeight).toBe("none");
    expect(cards()).toEqual(originalCards);
  });

  test("keeps empty data and malformed JSON on the existing raw-event path", async () => {
    await mount(`${responseEvent("response.created", "ok")}data:\n\ndata: {"broken":\n\n`);

    expect(cards()).toHaveLength(3);
    const raw = container.querySelectorAll("[data-testid='stream-raw']");
    expect(raw).toHaveLength(2);
    expect(raw[0]?.textContent).toBe("data:\n");
    expect(raw[1]?.textContent).toBe('data: {"broken":\n');
    expect(cards()[0]?.querySelector("[data-testid='stream-event-data']")).not.toBeNull();
    expect(cards()[1]?.querySelector("[data-testid='stream-event-data']")).toBeNull();
    expect(cards()[2]?.querySelector("[data-testid='stream-event-data']")).toBeNull();
  });

  test("keeps the [DONE] marker and empty-stream behavior", async () => {
    await mount(`${responseEvent("response.completed", "finished")}data: [DONE]\n\n`);

    expect(cards()).toHaveLength(2);
    const done = cards()[1]!;
    expect(done.querySelector("[data-testid='stream-done']")?.textContent).toBe("[DONE]");
    expect(done.getAttribute("data-event-type")).toBe("[DONE]");
    expect(done.querySelector("[data-testid='stream-event-toggle']")).toBeNull();

    await mount("");
    expect(container.querySelector("[data-testid='stream-empty']")?.textContent).toContain("Empty SSE stream");
    expect(container.querySelector("[data-testid='stream-stats']")?.textContent).toContain("0 events");
    expect(cards()).toHaveLength(0);
    expect(container.querySelector("[data-testid='stream-event-toggle']")).toBeNull();
  });
});
