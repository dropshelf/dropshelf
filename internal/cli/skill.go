package cli

import _ "embed"

// skillMD is the CLI's own skill, dropshelf-cli: how an agent works on drops with this CLI. It ships
// in the binary, so it always describes the commands of the CLI that installs it (CLI skills design).
//
//go:embed skill/dropshelf-cli/SKILL.md
var skillMD []byte

// skillName is the skill's name, its folder's name in every agent's skills directory.
const skillName = "dropshelf-cli"
