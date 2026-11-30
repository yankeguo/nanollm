import type { PageData } from "../types";
import { Head } from "../components/Head";

export function LoginPage({ initial }: { initial: PageData }) {
  return (
    <>
      <Head title={initial.title} />
      <form class="card w-[min(380px,92vw)] shadow-xl shadow-black/40 ring-1 ring-indigo-400/10" method="post" action="/login">
        <div class="flex flex-col gap-4 p-8">
          <div class="mb-1 h-0.5 w-10 rounded-full bg-indigo-400/70" />
          <div class="-mt-2 mb-1 flex flex-col items-start gap-2">
            <span class="icon-[lucide--zap] text-3xl text-indigo-400" />
            <h1 class="text-xl font-semibold tracking-tight text-white">nanollm</h1>
            <p class="-mt-2 text-sm text-zinc-500">Admin sign in</p>
          </div>
          {initial.login_error && <p class="flex items-center gap-2 rounded-lg bg-red-500/10 px-3 py-2 text-sm text-red-300 ring-1 ring-red-500/30 ring-inset"><span class="icon-[lucide--circle-alert] shrink-0" /> {initial.login_error}</p>}
          <div><label class="mb-1.5 block text-sm font-medium text-zinc-300" for="username"><span class="icon-[lucide--user] text-zinc-500" /> Username</label><input class="input" id="username" name="username" autocomplete="username" required autofocus /></div>
          <div><label class="mb-1.5 block text-sm font-medium text-zinc-300" for="password"><span class="icon-[lucide--lock] text-zinc-500" /> Password</label><input class="input" id="password" type="password" name="password" autocomplete="current-password" required /></div>
          <button type="submit" class="btn btn-primary mt-1"><span class="icon-[lucide--log-in]" /> Sign in</button>
        </div>
      </form>
    </>
  );
}
