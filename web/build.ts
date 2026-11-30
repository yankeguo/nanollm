// Bundles every TS, TSX, and CSS entry in src/entries into a self-contained
// IIFE per entry in dist/, named "<name>-<content-hash>.<ext>" so Go can serve
// them with immutable caching and templates only need the entry name prefix.
// CSS entries are compiled by the official Tailwind PostCSS plugin. main.css
// retains the Tailwind source paths declared in that file.
//
//   bun run build.ts           production build (minified)
//   bun run build.ts --watch   rebuild on change (inline sourcemaps)

import { readdir, readFile, rm } from "node:fs/promises";
import { join } from "node:path";
import * as esbuild from "esbuild";
import postcss from "postcss";
import tailwindcss from "@tailwindcss/postcss";

function isEnoent(err: unknown): boolean {
  return (
    typeof err === "object" &&
    err !== null &&
    "code" in err &&
    (err as { code?: unknown }).code === "ENOENT"
  );
}

// Remove stale hashed bundles before every build, including watch rebuilds.
// Dotfiles such as .gitkeep and unrelated files are left untouched.
async function cleanOutput(distDir: string): Promise<void> {
  let entries;
  try {
    entries = await readdir(distDir, { withFileTypes: true });
  } catch (err) {
    if (isEnoent(err)) return;
    throw err;
  }
  await Promise.all(
    entries.map(async (entry) => {
      if (!entry.isFile() || !/\.(js|css|map)$/.test(entry.name)) return;
      await rm(join(distDir, entry.name));
    }),
  );
}

async function run(): Promise<void> {
  const watch = process.argv.includes("--watch");
  const entryDir = "src/entries";
  const distDir = "dist";

  const entryPoints = (await readdir(entryDir, { withFileTypes: true }))
    .filter((entry) => entry.isFile() && /\.(ts|tsx|css)$/.test(entry.name))
    .map((entry) => entry.name)
    .sort()
    .map((name) => join(entryDir, name));

  if (entryPoints.length === 0) {
    throw new Error(`no entries found in ${entryDir}`);
  }

  const tailwind = postcss([
    tailwindcss({ optimize: watch ? false : { minify: true } }),
  ]);

  const cleanOutputPlugin: esbuild.Plugin = {
    name: "clean-output",
    setup(build) {
      build.onStart(() => cleanOutput(distDir));
    },
  };

  const tailwindPlugin: esbuild.Plugin = {
    name: "tailwind",
    setup(build) {
      build.onLoad({ filter: /\.css$/ }, async (args) => {
        const source = await readFile(args.path, "utf8");
        const result = await tailwind.process(source, { from: args.path });
        const watchFiles = [args.path];
        for (const message of result.messages) {
          if (message.type === "dependency" && message.file) watchFiles.push(message.file);
        }
        return { contents: result.css, loader: "css", watchFiles };
      });
    },
  };

  const options: esbuild.BuildOptions = {
    entryPoints,
    outdir: distDir,
    entryNames: "[name]-[hash]",
    bundle: true,
    format: "iife",
    target: "es2020",
    platform: "browser",
    jsx: "automatic",
    jsxImportSource: "preact",
    minify: !watch,
    sourcemap: watch ? "inline" : false,
    plugins: [cleanOutputPlugin, tailwindPlugin],
    logLevel: "info",
  };

  if (watch) {
    const ctx = await esbuild.context(options);
    await ctx.watch();
    console.log("watching");
    await new Promise(() => {});
  } else {
    await esbuild.build(options);
  }
}

if (import.meta.main) {
  await run();
}
