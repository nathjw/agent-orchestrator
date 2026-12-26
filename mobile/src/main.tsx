import { createRoot } from "react-dom/client";
import { App } from "./App";
import "./style.css";

const root = createRoot(document.getElementById("root")!);
root.render(<App port={window.aoBootstrap} />);
window.addEventListener("pagehide", () => root.unmount(), { once: true });
