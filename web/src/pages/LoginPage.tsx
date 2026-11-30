import { useEffect, useRef, useState } from "preact/hooks";
import type { PageData } from "../types";
import { Head } from "../components/Head";
import { Brand } from "../components/States";

export function LoginPage({ initial }: { initial: PageData }) {
  const [visible, setVisible] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const password = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (password.current) password.current.type = visible ? "text" : "password";
  }, [visible]);
  const invalid = Boolean(initial.login_error);
  return (
    <>
      <Head title={initial.title} />
      <main class="flex min-h-screen w-full items-center justify-center px-4 py-10">
        <div class="w-full max-w-md">
          <div class="mb-8 flex flex-col items-center text-center">
            <Brand />
            <p class="mt-4 text-sm leading-6 text-fg-muted">A clear view of your LLM traffic, usage, and call archives.</p>
          </div>
          <form
            class="card shadow-lg"
            method="post"
            action="/login"
            onSubmit={(event) => {
              if (event.currentTarget.checkValidity()) setSubmitting(true);
            }}
          >
            <div class="card-body p-7 sm:p-8">
              <div class="mb-6">
                <p class="eyebrow mb-2">Admin console</p>
                <h1 class="text-2xl font-semibold tracking-tight text-fg">Welcome back</h1>
                <p class="mt-1.5 text-sm text-fg-muted">Sign in to continue to your dashboard.</p>
              </div>
              {initial.login_error && (
                <p id="login-error" class="error-card mb-5" role="alert">
                  <span class="icon-[lucide--circle-alert] shrink-0" aria-hidden="true" />
                  <span>{initial.login_error}</span>
                </p>
              )}
              <div class="mb-4">
                <label class="field-label" for="username">Username</label>
                <div class="relative">
                  <span class="icon-[lucide--user] pointer-events-none absolute top-3 left-3 text-fg-subtle" aria-hidden="true" />
                  <input
                    class={`input pl-9${invalid ? " input-error" : ""}`}
                    id="username"
                    name="username"
                    autocomplete="username"
                    required
                    autofocus
                    readOnly={submitting}
                    aria-invalid={invalid || undefined}
                    aria-describedby={invalid ? "login-error" : undefined}
                  />
                </div>
              </div>
              <div class="mb-6">
                <label class="field-label" for="password">Password</label>
                <div class="relative">
                  <span class="icon-[lucide--lock-keyhole] pointer-events-none absolute top-3 left-3 text-fg-subtle" aria-hidden="true" />
                  <input
                    class={`input px-9${invalid ? " input-error" : ""}`}
                    id="password"
                    ref={password}
                    type="password"
                    name="password"
                    autocomplete="current-password"
                    required
                    readOnly={submitting}
                    aria-invalid={invalid || undefined}
                    aria-describedby={invalid ? "login-error" : undefined}
                  />
                  <button
                    type="button"
                    class="absolute top-1 right-1 inline-flex size-8 cursor-pointer items-center justify-center rounded-md text-fg-subtle hover:bg-surface-raised hover:text-fg"
                    aria-label={visible ? "Hide password" : "Show password"}
                    aria-pressed={visible}
                    disabled={submitting}
                    onClick={() => setVisible((value) => !value)}
                  >
                    <span class={visible ? "icon-[lucide--eye-off]" : "icon-[lucide--eye]"} />
                  </button>
                </div>
              </div>
              <button type="submit" class="btn btn-primary w-full" disabled={submitting} aria-busy={submitting}>
                <span class={submitting ? "icon-[lucide--loader-circle] animate-spin" : "icon-[lucide--log-in]"} aria-hidden="true" />
                {submitting ? "Signing in…" : "Sign in"}
              </button>
              <p class="mt-5 flex items-center justify-center gap-1.5 text-xs text-fg-subtle"><span class="icon-[lucide--shield-check]" /> Protected admin access</p>
            </div>
          </form>
        </div>
      </main>
    </>
  );
}
