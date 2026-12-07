import type { ExtensionAPI } from "@mariozechner/pi-coding-agent";
import { truncateToWidth } from "@mariozechner/pi-tui";

import { createAgentHudExtension } from "./extension.ts";

const extension = createAgentHudExtension({ truncateToWidth });

export default function agentHudPiExtension(pi: ExtensionAPI): void {
  extension(pi);
}
