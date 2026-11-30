import { hydrate } from "preact";
import { readInitialData } from "../lib/data";
import { LoginPage } from "../pages/LoginPage";

const root = document.getElementById("app");
if (root) hydrate(<LoginPage initial={readInitialData()} />, root);
