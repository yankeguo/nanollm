import "../test/dom";
import { afterEach, describe, expect, test } from "bun:test";
import { render } from "preact";
import { act } from "preact/test-utils";
import { LoginPage } from "./LoginPage";
import { pageData } from "../test/fixtures";

let container: HTMLDivElement;

afterEach(async () => {
  if (container) await act(async () => render(null, container));
  container?.remove();
  document.body.innerHTML = "";
});

function mount(error = "") {
  container = document.createElement("div");
  document.body.appendChild(container);
  render(<LoginPage initial={{ ...pageData("login"), login_error: error }} />, container);
  return container;
}

describe("LoginPage", () => {
  test("uses the shared card and exposes a generic accessible error", async () => {
    await act(async () => { mount("invalid username or password"); });
    const form = container.querySelector("form")!;
    expect(form.classList.contains("card")).toBe(true);
    expect(form.getAttribute("method")).toBe("post");
    expect(form.getAttribute("action")).toBe("/login");
    expect(container.querySelector("[role='alert']")?.textContent).toBe("invalid username or password");
    expect(container.textContent).not.toContain("database");
    for (const id of ["username", "password"]) {
      const input = container.querySelector(`#${id}`)!;
      expect(input.getAttribute("aria-invalid")).toBe("true");
      expect(input.getAttribute("aria-describedby")).toBe("login-error");
    }
    expect(container.querySelector("button[type='submit']")?.classList.contains("btn-primary")).toBe(true);
  });

  test("password visibility is a pressed, labelled toggle", async () => {
    await act(async () => { mount(); });
    const input = container.querySelector<HTMLInputElement>("#password")!;
    const toggle = container.querySelector<HTMLButtonElement>("button[aria-label='Show password']")!;
    expect(input.type).toBe("password");
    await act(async () => toggle.click());
    expect(input.type).toBe("text");
    expect(toggle.getAttribute("aria-label")).toBe("Hide password");
    expect(toggle.getAttribute("aria-pressed")).toBe("true");
    await act(async () => toggle.click());
    expect(input.type).toBe("password");
  });

  test("valid submission locks credentials without dropping form fields and shows loading state", async () => {
    await act(async () => { mount(); });
    container.querySelector<HTMLInputElement>("#username")!.value = "admin";
    container.querySelector<HTMLInputElement>("#password")!.value = "secret";
    const event = new Event("submit", { bubbles: true, cancelable: true });
    await act(async () => {
      container.querySelector("form")!.dispatchEvent(event);
      expect(event.defaultPrevented).toBe(false);
      event.preventDefault();
    });
    const submit = container.querySelector<HTMLButtonElement>("button[type='submit']")!;
    expect(submit.disabled).toBe(true);
    expect(submit.getAttribute("aria-busy")).toBe("true");
    expect(submit.textContent).toContain("Signing in");
    const submitted = new FormData(container.querySelector("form")!);
    expect(submitted.get("username")).toBe("admin");
    expect(submitted.get("password")).toBe("secret");
    expect(container.querySelector<HTMLInputElement>("#username")!.readOnly).toBe(true);
    expect(container.querySelector<HTMLInputElement>("#password")!.readOnly).toBe(true);
    expect(submit.querySelector(".animate-spin")).not.toBeNull();
  });
});
