import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import "@ros/ui/src/styles.css";
import "./admin.css";
import { App } from "./App";

createRoot(document.getElementById("root")!).render(<StrictMode><App /></StrictMode>);
