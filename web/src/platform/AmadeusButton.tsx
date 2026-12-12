import { createAssistantButton } from "@fpl/assistant-runtime/workshop-entry";
import { useAccountPermission } from "./auth/AccountAccess";

export const AmadeusButton = createAssistantButton(useAccountPermission);
