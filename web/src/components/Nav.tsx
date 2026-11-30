import type { ComponentChildren } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import { Head } from "./Head";
import { Brand, ErrorState } from "./States";

const items = [
  { key: "usage", label: "Usage", icon: "icon-[lucide--chart-no-axes-combined]" },
  { key: "calls", label: "Calls", icon: "icon-[lucide--list-filter]" },
];

export function Nav({ active, usageURL, callsURL }: { active: string; usageURL: string; callsURL: string }) {
  const [open, setOpen] = useState(false);
  const [signingOut, setSigningOut] = useState(false);
  const [logoutError, setLogoutError] = useState("");
  const menuButton = useRef<HTMLButtonElement>(null);
  const signOut = async (event: SubmitEvent) => {
    event.preventDefault();
    if (signingOut) return;
    setSigningOut(true);
    setLogoutError("");
    try {
      // A same-origin fetch preserves the admin Origin contract even in browsers
      // that emit Origin:null for a native form-navigation POST.
      const response = await fetch("/logout", { method: "POST", credentials: "same-origin" });
      if (!response.ok) throw new Error("logout failed");
      window.location.assign("/login");
    } catch {
      setLogoutError("Sign out failed. Please try again.");
      setSigningOut(false);
    }
  };
  useEffect(() => {
    if (!open) return;
    const close = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        setOpen(false);
        menuButton.current?.focus();
      }
    };
    window.addEventListener("keydown", close);
    return () => window.removeEventListener("keydown", close);
  }, [open]);
  const links = items.map((item) => {
    const href = item.key === "usage" ? usageURL || "/usage" : callsURL || "/calls";
    const current = active === item.key;
    return (
      <a
        key={item.key}
        class={`nav-link${current ? " active" : ""}`}
        href={href}
        aria-current={current ? "page" : undefined}
        onClick={() => setOpen(false)}
      >
        <span class={item.icon} aria-hidden="true" /> {item.label}
      </a>
    );
  });
  return (
    <header class="sticky top-0 z-20 border-b border-edge/90 bg-canvas/90 backdrop-blur-xl">
      <div class="mx-auto flex max-w-[90rem] items-center gap-3 px-4 py-3 sm:px-6">
        <a href={usageURL || "/usage"} aria-label="nanollm usage dashboard" class="rounded-xl"><Brand /></a>
        <nav class="ms-4 me-auto hidden gap-1 sm:flex" aria-label="Admin">{links}</nav>
        <button
          ref={menuButton}
          type="button"
          class="icon-btn ms-auto sm:hidden"
          aria-label={open ? "Close navigation" : "Open navigation"}
          aria-expanded={open}
          aria-controls="mobile-navigation"
          onClick={() => setOpen((value) => !value)}
        >
          <span class={open ? "icon-[lucide--x]" : "icon-[lucide--menu]"} />
        </button>
        {logoutError && <span class="text-xs text-danger" role="alert">{logoutError}</span>}
        <form method="post" action="/logout" onSubmit={signOut}>
          <button type="submit" class="btn btn-sm btn-ghost" title="Sign out" disabled={signingOut} aria-busy={signingOut}>
            <span class={signingOut ? "icon-[lucide--loader-circle] animate-spin" : "icon-[lucide--log-out]"} />
            <span class="hidden md:inline">{signingOut ? "Signing out…" : "Sign out"}</span><span class="sr-only md:hidden">Sign out</span>
          </button>
        </form>
      </div>
      {open && <nav id="mobile-navigation" class="flex flex-col gap-1 border-t border-edge px-4 py-3 sm:hidden" aria-label="Mobile admin">{links}</nav>}
    </header>
  );
}

export function PageError({ message }: { message: string }) {
  if (!message) return null;
  return <div class="mb-5"><ErrorState title="Could not refresh this view" message={message} /></div>;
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
      <main class="mx-auto max-w-[90rem] px-4 py-7 sm:px-6 sm:py-9">{children}</main>
    </>
  );
}
