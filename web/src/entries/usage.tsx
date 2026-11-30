import { hydrate } from "preact";
import { readInitialData } from "../lib/data";
import { UsagePage } from "../pages/UsagePage";

const root = document.getElementById("app");
if (root) hydrate(<UsagePage initial={readInitialData()} />, root);
