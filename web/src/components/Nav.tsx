import type { ComponentChildren } from "preact";
import { Head } from "./Head";

export function Nav({ active, usageURL, callsURL }: { active: string; usageURL: string; callsURL: string }) {
  return (
    <header class="sticky top-0 z-10 border-b border-zinc-800 bg-zinc-950/80 backdrop-blur">
      <div class="flex flex-wrap items-center gap-x-3 gap-y-2 px-4 py-3 sm:px-6">
        <span class="flex items-center gap-2 text-lg font-semibold tracking-tight text-white">
          <span class="icon-[lucide--zap] text-indigo-400" /> nanollm
        </span>
        <nav class="me-auto flex gap-1" aria-label="Admin">
          <a class={`nav-link${active === "usage" ? " active" : ""}`} href={usageURL || "/usage"}>
            <span class="icon-[lucide--activity]" /> Usage
          </a>
          <a class={`nav-link${active === "calls" ? " active" : ""}`} href={callsURL || "/calls"}>
            <span class="icon-[lucide--list]" /> Calls
          </a>
        </nav>
        <form method="post" action="/logout">
          <button type="submit" class="btn btn-sm btn-outline-secondary">
            <span class="icon-[lucide--log-out]" /> Sign out
          </button>
        </form>
      </div>
    </header>
  );
}

export function PageError({ message }: { message: string }) {
  if (!message) return null;
  return (
    <p class="mb-4 rounded-lg border border-red-900 bg-red-500/10 px-3 py-2 text-sm text-red-300" role="alert">
      {message}
    </p>
  );
}

export function AdminShell({
  title,
  nav,
  usageURL,
  callsURL,
  children,
}: {
  title: string;
  nav: string;
  usageURL: string;
  callsURL: string;
  children: ComponentChildren;
}) {
  return (
    <>
      <Head title={title} />
      <Nav active={nav} usageURL={usageURL} callsURL={callsURL} />
      <main class="mx-auto max-w-7xl px-4 py-6 sm:px-6">{children}</main>
    </>
  );
}
