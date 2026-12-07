package schemas

import _ "embed"

// ConfigSchemaJSON holds the embedded JSON Schema for config.jsonc and .agent-hud.jsonc.
//
//go:embed config.schema.json
var ConfigSchemaJSON []byte
