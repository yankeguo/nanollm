import type { ComponentChildren } from "preact";

export function Brand({ compact = false }: { compact?: boolean }) {
  return (
    <span class="inline-flex items-center gap-2.5">
      <span class="brand-mark" aria-hidden="true"><span class="icon-[lucide--zap] text-lg" /></span>
      {!compact && <span class="text-lg font-semibold tracking-[-0.025em] text-fg">nanollm</span>}
    </span>
  );
}

export function PageHeading({
  eyebrow,
  title,
  description,
  actions,
}: {
  eyebrow: string;
  title: string;
  description: string;
  actions?: ComponentChildren;
}) {
  return (
    <div class="mb-6 flex flex-wrap items-end justify-between gap-4">
      <div>
        <p class="eyebrow mb-2">{eyebrow}</p>
        <h1 class="page-title">{title}</h1>
        <p class="mt-2 max-w-2xl text-sm leading-6 text-fg-muted">{description}</p>
      </div>
      {actions && <div class="flex w-full items-center gap-2 sm:w-auto">{actions}</div>}
    </div>
  );
}

export function EmptyState({
  icon = "icon-[lucide--inbox]",
  title,
  description,
  children,
}: {
  icon?: string;
  title: string;
  description: string;
  children?: ComponentChildren;
}) {
  return (
    <div class="empty" data-testid="empty-state">
      <span class="empty-icon" aria-hidden="true"><span class={icon} /></span>
      <h2 class="text-base font-semibold text-fg">{title}</h2>
      <p class="max-w-md leading-6">{description}</p>
      {children}
    </div>
  );
}

export function ErrorState({ title = "Something went wrong", message }: { title?: string; message: string }) {
  return (
    <div class="error-card" role="alert">
      <span class="icon-[lucide--circle-alert] mt-0.5 text-lg" aria-hidden="true" />
      <div>
        <h2 class="font-semibold">{title}</h2>
        <p class="mt-1 break-words">{message}</p>
      </div>
    </div>
  );
}

export function Skeleton({ class: className = "h-4 w-full" }: { class?: string }) {
  return <div class={`skeleton ${className}`} aria-hidden="true" />;
}

export function LoadingBlock({ label, rows = 3 }: { label: string; rows?: number }) {
  return (
    <div class="card card-body" role="status" aria-live="polite" data-testid="loading-skeleton">
      <span class="sr-only">{label}</span>
      <Skeleton class="mb-5 h-5 w-40" />
      <div class="flex flex-col gap-3" aria-hidden="true">
        {Array.from({ length: rows }, (_, index) => <Skeleton key={index} class="h-11 w-full" />)}
      </div>
    </div>
  );
}
