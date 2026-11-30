import { useEffect } from "preact/hooks";

export function Head({ title }: { title: string }) {
  useEffect(() => {
    document.title = title;
  }, [title]);
  return null;
}
