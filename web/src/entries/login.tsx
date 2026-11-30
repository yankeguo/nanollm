import { hydrate } from "preact";
import { readInitialData } from "../lib/data";
import { LoginPage } from "../pages/LoginPage";

const root = document.getElementById("app");
if (root) {
  document.body.className = "flex min-h-screen items-center justify-center px-4";
  hydrate(<LoginPage initial={readInitialData()} />, root);
}
