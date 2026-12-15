package agenthud

import "embed"

// PiPackageFS embeds the single-source offline Pi extension package directly from the repository root.
//
//go:embed package.json adapters/pi/index.ts adapters/pi/extension.ts adapters/pi/client.ts adapters/pi/state.ts adapters/pi/binary.ts adapters/pi/commands.ts skills/agent-hud/SKILL.md
var PiPackageFS embed.FS
