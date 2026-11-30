import { hydrate } from "preact";
import { readInitialData } from "../lib/data";
import { DetailPage } from "../pages/DetailPage";

const root = document.getElementById("app");
if (root) hydrate(<DetailPage initial={readInitialData()} />, root);
