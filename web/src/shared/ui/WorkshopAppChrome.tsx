import { fetchApiJson } from "@platform/api/client";
import { createWorkshopChrome } from "@fpl/controls/workshop-chrome";
import { ThemeToggle } from "@fpl/theme/react";

export const { WorkshopAppChrome, WorkshopSearch } =
  createWorkshopChrome(ThemeToggle, fetchApiJson);
