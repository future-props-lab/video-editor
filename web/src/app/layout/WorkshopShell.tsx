import { WorkshopShell as SharedShell } from "@fpl/core-ui/shell";
import type { ComponentProps } from "react";
import { ApplicationPage } from "./ApplicationPage";
import "@fpl/controls/workshop-shell.css";
import "./video-shell-overrides.css";
import "@fpl/core-ui/shell.css";

/** Business pages and their loading boundary remain application-owned. */
export function WorkshopShell({ children, ...props }: ComponentProps<typeof SharedShell>) {
  return <SharedShell {...props}><ApplicationPage>{children}</ApplicationPage></SharedShell>;
}
