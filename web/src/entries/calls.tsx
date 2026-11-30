import { hydrate } from "preact";
import { readInitialData } from "../lib/data";
import { CallsPage } from "../pages/CallsPage";

const root = document.getElementById("app");
if (root) hydrate(<CallsPage initial={readInitialData()} />, root);
