import type { ExtensionAPI } from "@mariozechner/pi-coding-agent";
import { truncateToWidth, visibleWidth } from "@mariozechner/pi-tui";

import { createAgentHudExtension } from "./extension.ts";

const extension = createAgentHudExtension({ truncateToWidth, visibleWidth });

export default function agentHudPiExtension(pi: ExtensionAPI): void {
  extension(pi);
}
