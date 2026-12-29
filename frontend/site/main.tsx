import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import "@jacktea/kdoc-renderer/styles.css";
import "./styles.css";
import { App } from "./App.tsx";

const rootEl = document.getElementById("root");
if (rootEl) {
  createRoot(rootEl).render(
    <StrictMode>
      <App />
    </StrictMode>,
  );
}
