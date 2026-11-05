import React from "react";
import ReactDOM from "react-dom/client";
import App from "./App";
import OutputWindow from "./workbench/OutputWindow";
import { installComposeGlow } from "./workbench/ime";
import "./styles.css";
import "./workbench/theme.css";
import "./workbench/workbench.css";

// A window of its own (a verification's output, spec 29) loads the same page
// with what to show in its address.
const q = new URLSearchParams(location.search);

// The word being composed with an input method lights up while it is composed.
installComposeGlow();

ReactDOM.createRoot(document.getElementById("root") as HTMLElement).render(
  <React.StrictMode>
    {q.get("popup") === "output" ? <OutputWindow project={q.get("project") ?? ""} id={q.get("id") ?? ""} title={q.get("title") ?? ""} /> : <App />}
  </React.StrictMode>,
);
